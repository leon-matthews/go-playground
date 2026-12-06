// Package filter implements a split-block Bloom filter over 20-byte SHA-1
// hashes, tuned for fast, lock-free, parallel membership queries.
//
// Build a filter in memory with [New], adding every hash to the [Builder], then
// persist it with [Builder.Write]. [Open] memory-maps the file read-only as a
// [Filter] for queries.
//
// Each element maps to a single 512-bit block (one cache line) and sets a
// tunable number of probe bits spread round-robin across the block's eight
// 64-bit words. A query therefore touches exactly one cache line.
//
// # Sizing and tuning
//
// The false-positive rate is fixed by just two quantities: the load, meaning
// the mean entries per block (expected corpus size / NumBlocks), and the probe
// count. To size a filter, turn the memory budget into a block count with
// [BlocksForBytes], compute the load, then round it up to the nearest row here
// and use that row's probe count:
//
//	load  probes  false-positive rate
//	   4      24  1 in 100 billion
//	   6      24  1 in 1.7 billion
//	   8      24  1 in 86 million
//	  10      16  1 in 11 million
//	  12      16  1 in 2.2 million
//	  16      16  1 in 175,000
//	  20      16  1 in 25,600
//	  24      16  1 in 5,600
//	  32       8  1 in 1,100
//	  48       8  1 in 131
//	  64       8  1 in 34
//
// Keep the probe count a multiple of eight so every word carries an equal
// share; the unrestricted optimum sometimes sits elsewhere but is never more
// than a few percent better. Never use fewer than eight probes: probe j only
// ever touches word j mod 8, so any word beyond the probe count is pure wasted
// memory.
//
// The table is the exact expectation for this structure: a block receives a
// Poisson(load) number of entries, a word holding w of its 64 bits matches c
// fresh probe bits with chance (w/64)^c, and a query is a false positive when
// all eight words match. Halving the load (doubling memory) therefore improves
// the rate by much more than half, and the Poisson tail of overloaded blocks
// is why a split-block filter cannot match a textbook Bloom filter's rate for
// the same memory - that is the price of one-cache-line queries.
package filter

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"
)

const (
	magic       = "PWNEDPASSWORDS"
	magicLength = len(magic)
	version     = 4    // bump on any change to block layout or probe placement
	headerSize  = 4096 // header bytes before the data; multiple of 8 keeps words aligned
)

// ErrStale reports that the filter was built from a different source database
// than the one presented, so it must be rebuilt.
var ErrStale = errors.New("filter is stale: source database has changed")

// A Filter is a built filter, memory-mapped read-only from its file by [Open].
// It is safe for concurrent use.
type Filter struct {
	bloom
	mapping []byte // the whole mapped file, header included
}

// header is the metadata at the front of a filter file. Field order and types
// define the little-endian on-disk layout; do not reorder. The source fields
// fingerprint the database the filter was built from, letting Open detect a
// stale filter.
type header struct {
	Magic       [magicLength]byte
	Version     uint32
	NumBlocks   uint64
	NumEntries  uint64
	SourceSize  uint64
	SourceMtime uint64
	Probes      uint32
}

// encode lays the header out in its fixed on-disk format.
func (h header) encode() []byte {
	buf := make([]byte, headerSize)
	copy(h.Magic[:], magic)
	h.Version = version
	binary.Encode(buf, binary.LittleEndian, h) // cannot fail: buf exceeds Size(h)
	return buf
}

// decodeHeader parses an on-disk header, rejecting foreign, newer, or corrupt files.
func decodeHeader(buf []byte) (header, error) {
	var h header
	binary.Decode(buf, binary.LittleEndian, &h)
	if string(h.Magic[:]) != magic {
		return header{}, errors.New("not a filter file")
	}
	if h.Version != version {
		return header{}, fmt.Errorf("unsupported filter version %d", h.Version)
	}
	if err := checkShape(h.NumBlocks, int(h.Probes)); err != nil {
		return header{}, fmt.Errorf("corrupt header: %w", err)
	}
	return h, nil
}

// sourceFingerprint returns the size and modification time that identify one
// version of the source database.
func sourceFingerprint(path string) (size, mtime uint64, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, fmt.Errorf("stat source %q: %w", path, err)
	}
	return uint64(info.Size()), uint64(info.ModTime().UnixNano()), nil
}

// Open memory-maps the filter at path read-only.
// It returns [ErrStale] if the filter was built from a different sourcePath
// than the current one, and fails on a big-endian host.
func Open(path, sourcePath string) (*Filter, error) {
	if !littleEndian {
		return nil, errByteOrder
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	// The mapping outlives the descriptor, so the file is closed whatever happens
	defer file.Close()

	var buf [headerSize]byte
	if _, err = io.ReadFull(file, buf[:]); err != nil {
		return nil, fmt.Errorf("reading filter header: %w", err)
	}
	hdr, err := decodeHeader(buf[:])
	if err != nil {
		return nil, fmt.Errorf("%q: %w", path, err)
	}

	sourceSize, sourceMtime, err := sourceFingerprint(sourcePath)
	if err != nil {
		return nil, err
	}
	if sourceSize != hdr.SourceSize || sourceMtime != hdr.SourceMtime {
		return nil, ErrStale
	}

	// decodeHeader capped NumBlocks, so neither length can overflow
	dataLen := int(hdr.NumBlocks) * bytesPerBlock
	mapLen := headerSize + dataLen
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() != int64(mapLen) {
		return nil, fmt.Errorf("filter %q is truncated", path)
	}

	// Map from offset zero, which is always page-aligned, and index past the
	// header, so the mapping works whatever the system page size.
	mapping, err := syscall.Mmap(int(file.Fd()), 0, mapLen, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("mmap filter: %w", err)
	}

	words := unsafe.Slice((*uint64)(unsafe.Pointer(&mapping[headerSize])), dataLen/8)
	f := &Filter{bloom: newBloom(words, hdr.NumBlocks, int(hdr.Probes)), mapping: mapping}
	f.NumEntries = hdr.NumEntries
	return f, nil
}

// Contains reports whether a hash may be present.
// False positives are possible; false negatives are not.
func (f *Filter) Contains(hash SHA1Hash) bool {
	return f.contains(hash)
}

// Close unmaps the filter, which must not be used afterwards.
func (f *Filter) Close() error {
	if f.mapping == nil {
		return nil
	}
	err := syscall.Munmap(f.mapping)
	f.mapping, f.words = nil, nil
	return err
}
