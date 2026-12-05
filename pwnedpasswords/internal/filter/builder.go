package filter

import (
	"os"
	"unsafe"
)

// A Builder is a filter under construction in memory.
// Add every hash, then persist the filter with [Builder.Write].
// It is not safe for concurrent use.
type Builder struct {
	bloom
}

// New allocates an empty filter with numBlocks blocks, which must be a power of
// two, setting probes bits per element.
// It fails on a big-endian host, as filter files are little-endian.
func New(numBlocks uint64, probes int) (*Builder, error) {
	if !littleEndian {
		return nil, errByteOrder
	}
	if err := checkShape(numBlocks, probes); err != nil {
		return nil, err
	}
	words := make([]uint64, numBlocks*wordsPerBlock)
	return &Builder{bloom: newBloom(words, numBlocks, probes)}, nil
}

// Add inserts a hash, counting it in NumEntries.
// Adding hashes in sorted order is much faster for a filter larger than the CPU caches.
func (b *Builder) Add(hash SHA1Hash) {
	b.add(hash)
}

// Write persists the filter to path, recording sourcePath's fingerprint so a
// later [Open] can detect a stale filter.
// Everything is written to a temporary file beside path, which is then
// atomically renamed into place.
func (b *Builder) Write(path, sourcePath string) error {
	sourceSize, sourceMtime, err := sourceFingerprint(sourcePath)
	if err != nil {
		return err
	}

	tmp := path + ".tmp"
	file, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // no-op once renamed below; cleans up in case of an error

	hdr := header{
		NumBlocks:   b.NumBlocks,
		NumEntries:  b.NumEntries,
		SourceSize:  sourceSize,
		SourceMtime: sourceMtime,
		Probes:      uint32(b.probes),
	}
	// words is never resliced or reallocated, so reinterpreting it as bytes
	// for one sequential write is safe.
	data := unsafe.Slice((*byte)(unsafe.Pointer(&b.words[0])), len(b.words)*8)

	_, err = file.Write(hdr.encode())
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
