package ark

import (
	"encoding/binary"
	"math"
)

// The EC value codec. A chunk vector is stored as int8 (R3749): a tag byte,
// the scale, the inverse norm of the int8 values, then one int8 per
// dimension. Values written before the int8 migration are float32, whose
// length is always a multiple of 4; an int8 value's length (dimensions +
// vecInt8Header) is not, for any even dimension count, so the length says
// which encoding a value uses (R3751).

// CRC: crc-Store.md | R3757, R3885 -- EC and EW use this codec; ED, EF and EV stay float32 through float32ToBytes.

const (
	vecInt8Tag    = 0xA8
	vecInt8Header = 9 // tag + scale float32 + inverse norm float32
)

// isInt8Vec reports whether b is a value in the int8 encoding.
// CRC: crc-Store.md | R3751
func isInt8Vec(b []byte) bool {
	return len(b)%4 != 0 && len(b) > vecInt8Header && b[0] == vecInt8Tag
}

// chunkVecDim returns a stored value's dimension, and false when the value is
// not a vector: the zero-length tag-only sentinel, or a length neither
// encoding produces.
// CRC: crc-Store.md | R3751, R3752
func chunkVecDim(b []byte) (int, bool) {
	switch {
	case len(b) == 0:
		return 0, false
	case len(b)%4 == 0:
		return len(b) / 4, true
	case isInt8Vec(b):
		return len(b) - vecInt8Header, true
	}
	return 0, false
}

// encodeChunkVec quantizes vec per vector and symmetrically: scale is the
// largest absolute component over 127, each component is rounded to the
// nearest multiple of scale, and the inverse norm of the int8 values is
// stored so a scan needs no per-vector norm. An all-zero vector stores scale
// and inverse norm 0; an empty one (the tag-only sentinel) encodes empty.
// CRC: crc-Store.md | R3749, R3750, R3755
func encodeChunkVec(vec []float32) []byte {
	if len(vec) == 0 {
		return []byte{} // the tag-only sentinel stays zero-length (R3751)
	}
	buf := make([]byte, vecInt8Header+len(vec))
	buf[0] = vecInt8Tag
	var maxAbs float64
	for _, x := range vec {
		maxAbs = math.Max(maxAbs, math.Abs(float64(x)))
	}
	if maxAbs == 0 {
		return buf
	}
	scale := maxAbs / 127
	var normSq float64
	for i, x := range vec {
		q := math.Max(-127, math.Min(127, math.Round(float64(x)/scale)))
		buf[vecInt8Header+i] = byte(int8(q))
		normSq += q * q
	}
	binary.LittleEndian.PutUint32(buf[1:], math.Float32bits(float32(scale)))
	binary.LittleEndian.PutUint32(buf[5:], math.Float32bits(float32(1/math.Sqrt(normSq))))
	return buf
}

// decodeChunkVec returns the float32 vector a stored value holds, in either
// encoding; an int8 value decodes to its values times its scale. A value that
// is not a vector decodes to an empty slice, as the tag-only sentinel always
// has.
// CRC: crc-Store.md | R3754
func decodeChunkVec(b []byte) []float32 {
	if !isInt8Vec(b) {
		return bytesToFloat32(b)
	}
	scale := math.Float32frombits(binary.LittleEndian.Uint32(b[1:]))
	vals := b[vecInt8Header:]
	vec := make([]float32, len(vals))
	for i, v := range vals {
		vec[i] = float32(int8(v)) * scale
	}
	return vec
}

// cosineFromBytes computes the cosine similarity between a query vector and
// a stored value in either encoding, without allocating. An int8 value is
// scored through its stored inverse norm, so its loop is a dot product alone.
// CRC: crc-Librarian.md | R3753
func cosineFromBytes(raw []byte, query []float32, queryNorm float64) float64 {
	if queryNorm == 0 {
		return 0
	}
	if isInt8Vec(raw) {
		invNorm := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[5:])))
		vals := raw[vecInt8Header:]
		var dot float64
		for i, q := range query {
			dot += float64(int8(vals[i])) * float64(q)
		}
		return dot * invNorm / queryNorm
	}
	var dot, normSq float64
	for i, q := range query {
		bits := binary.LittleEndian.Uint32(raw[i*4:])
		x := float64(math.Float32frombits(bits))
		dot += x * float64(q)
		normSq += x * x
	}
	denom := queryNorm * math.Sqrt(normSq)
	if denom == 0 {
		return 0
	}
	return dot / denom
}
