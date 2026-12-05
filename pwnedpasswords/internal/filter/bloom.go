package filter

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
)

const (
	bytesPerBlock = 64 // 512 bits, one x86-64 cache line
	wordsPerBlock = 8
	wordIndexBits = 6  // bits needed to address one bit within a 64-bit word
	maxProbes     = 64 // upper bound on probes, sizing the salt table

	// maxBlocks keeps the byte length of a mapped filter file within an int
	maxBlocks = (math.MaxInt - headerSize) / bytesPerBlock
)

// errByteOrder reports a big-endian host, which cannot read the filter's native words.
var errByteOrder = errors.New("filter files need a little-endian host")

// littleEndian reports whether the host stores words little-endian, as filter files do.
var littleEndian = binary.NativeEndian.Uint16([]byte{1, 0}) == 1

// SHA1Hash is a 20-byte SHA-1 digest, the sole element type of the filter.
type SHA1Hash [20]byte

// bloom is the split-block Bloom filter shared by [Builder] and [Filter].
type bloom struct {
	words  []uint64 // NumBlocks * wordsPerBlock words
	shift  uint     // 64 - log2(NumBlocks), leaving the top bits as the block index
	probes int      // bits set per element, spread across the eight words

	// NumEntries is the number of hashes added to the filter.
	NumEntries uint64

	// NumBlocks is the block count, always a power of two.
	NumBlocks uint64
}

// checkShape reports an error unless numBlocks and probes describe a usable filter.
func checkShape(numBlocks uint64, probes int) error {
	if numBlocks == 0 || numBlocks&(numBlocks-1) != 0 {
		return fmt.Errorf("numBlocks must be a power of two, got %d", numBlocks)
	}
	if numBlocks > maxBlocks {
		return fmt.Errorf("numBlocks must be at most %d, got %d", uint64(maxBlocks), numBlocks)
	}
	if probes < 1 || probes > maxProbes {
		return fmt.Errorf("probes must be between 1 and %d, got %d", maxProbes, probes)
	}
	return nil
}

// newBloom wraps words as a filter of numBlocks blocks, setting probes bits per element.
func newBloom(words []uint64, numBlocks uint64, probes int) bloom {
	return bloom{
		words:     words,
		shift:     64 - uint(bits.TrailingZeros64(numBlocks)),
		probes:    probes,
		NumBlocks: numBlocks,
	}
}

// BlocksForBytes returns the largest power-of-two block count that fits within
// size bytes.
func BlocksForBytes(size uint64) uint64 {
	blocks := size / bytesPerBlock
	if blocks < 1 {
		return 1
	}
	return uint64(1) << (bits.Len64(blocks) - 1)
}

// add inserts a hash, counting it in NumEntries.
func (b *bloom) add(hash SHA1Hash) {
	// Find the hash's block, then set b.probes of its bits across the eight words
	base, masks := locate(hash, b.shift, b.probes)
	for i := range wordsPerBlock {
		b.words[base+uint64(i)] |= masks[i]
	}
	b.NumEntries++
}

// contains reports whether a hash may be present.
func (b *bloom) contains(hash SHA1Hash) bool {
	base, masks := locate(hash, b.shift, b.probes)
	for i := range wordsPerBlock {
		// If any bits from mask are not set, the entry CANNOT exist
		if b.words[base+uint64(i)]&masks[i] != masks[i] {
			return false
		}
	}

	// If all bits from mask are set, the entry PROBABLY exists
	return true
}

// probeSalts holds one fixed odd multiplier per probe. locate mixes the element
// seed against a distinct salt for each probe, so the probes fall on independent
// bits instead of the low-entropy arithmetic progression an in-block double hash
// would give.
var probeSalts = makeProbeSalts()

// makeProbeSalts derives the salt table with splitmix64, a deterministic mixer,
// so the multipliers are well spread yet fixed and reproducible.
func makeProbeSalts() [maxProbes]uint64 {
	var salts [maxProbes]uint64
	state := uint64(0x9E3779B97F4A7C15)
	for i := range salts {
		state += 0x9E3779B97F4A7C15
		z := state
		z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
		z = (z ^ (z >> 27)) * 0x94D049BB133111EB
		z ^= z >> 31
		salts[i] = z | 1 // force odd, as multiply-shift requires
	}
	return salts
}

// locate picks both which block to use, and which bits to use inside that block.
//
// The block index is the top bits of the first eight digest bytes, read
// big-endian, so hashes in sorted order fill the blocks in ascending order.
// Each probe then sets one bit in a round-robin word, taking the bit from the
// top bits of a second eight-byte seed multiplied by that probe's salt. Mixing
// the whole 64-bit seed on every probe is what keeps the false-positive rate at
// its designed level.
func locate(hash SHA1Hash, shift uint, probes int) (base uint64, masks [wordsPerBlock]uint64) {
	blockHash := binary.BigEndian.Uint64(hash[0:8])
	seed := binary.BigEndian.Uint64(hash[8:16])

	// A one-block filter shifts by 64, which Go defines to give zero
	base = (blockHash >> shift) * wordsPerBlock

	// Every probe hashes the same seed, digest bytes 8 to 15, with its own salt
	for j := range probes {
		bit := (seed * probeSalts[j]) >> (64 - wordIndexBits)
		masks[j&(wordsPerBlock-1)] |= uint64(1) << bit
	}
	return base, masks
}
