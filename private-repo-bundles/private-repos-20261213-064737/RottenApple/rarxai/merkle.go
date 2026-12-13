package rarxai

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
)

// ChunkSize is the payload chunk size: 1 MiB, the same as RedX packs (SPEC §8.2).
const ChunkSize = 1 << 20

// HashSize is the size of a SHA-256 digest.
const HashSize = 32

// leafHash is SHA256(0x00 || chunk); node is SHA256(0x01 || left || right). The prefixes stop a
// leaf from being confused with an inner node.
func leafHash(chunk []byte) [HashSize]byte {
	h := sha256.New()
	h.Write([]byte{0})
	h.Write(chunk)
	var out [HashSize]byte
	h.Sum(out[:0])
	return out
}

func nodeHash(l, r [HashSize]byte) [HashSize]byte {
	h := sha256.New()
	h.Write([]byte{1})
	h.Write(l[:])
	h.Write(r[:])
	var out [HashSize]byte
	h.Sum(out[:0])
	return out
}

// emptyRoot is the root of a tree with no chunks.
var emptyRoot = sha256.Sum256([]byte{2})

// Root computes the Merkle root of the leaf hashes. An odd node at any level is promoted
// unchanged (the leaf count is fixed by the header, so this is unambiguous).
func Root(leaves [][HashSize]byte) [HashSize]byte {
	if len(leaves) == 0 {
		return emptyRoot
	}
	level := append([][HashSize]byte(nil), leaves...)
	for len(level) > 1 {
		next := make([][HashSize]byte, 0, (len(level)+1)/2)
		for i := 0; i < len(level); i += 2 {
			if i+1 < len(level) {
				next = append(next, nodeHash(level[i], level[i+1]))
			} else {
				next = append(next, level[i])
			}
		}
		level = next
	}
	return level[0]
}

// numChunks is the leaf count for a payload length.
func numChunks(payloadLen int64) int64 { return (payloadLen + ChunkSize - 1) / ChunkSize }

// HashChunks reads r to EOF in 1 MiB chunks and returns the leaf hashes and total length.
func HashChunks(r io.Reader) ([][HashSize]byte, int64, error) {
	var leaves [][HashSize]byte
	var total int64
	buf := make([]byte, ChunkSize)
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			leaves = append(leaves, leafHash(buf[:n]))
			total += int64(n)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return leaves, total, nil
		}
		if err != nil {
			return nil, total, err
		}
	}
}

// HexRoot formats a root as "sha256:<hex>".
func HexRoot(root [HashSize]byte) string { return "sha256:" + hex.EncodeToString(root[:]) }
