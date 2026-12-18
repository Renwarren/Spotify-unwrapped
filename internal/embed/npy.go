package embed

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

type npyType interface {
	float32 | uint32 | int32 | uint8
}

// WriteNPY writes data as a NumPy .npy file that numpy.load reads directly:
// one-dimensional for shape [n], row by row for shape [rows, cols].
func WriteNPY[T npyType](w io.Writer, shape []int, data []T) error {
	n := 1
	for _, d := range shape {
		n *= d
	}
	if n != len(data) {
		return fmt.Errorf("embed: shape %v needs %d values, got %d", shape, n, len(data))
	}

	var dims string
	if len(shape) == 1 {
		dims = fmt.Sprintf("(%d,)", shape[0])
	} else {
		parts := make([]string, len(shape))
		for i, d := range shape {
			parts[i] = fmt.Sprint(d)
		}
		dims = "(" + strings.Join(parts, ", ") + ")"
	}
	header := fmt.Sprintf("{'descr': '%s', 'fortran_order': False, 'shape': %s, }", descr[T](), dims)
	// The whole preamble (magic, version, length, header) must fill a multiple
	// of 64 bytes, with the header ending in a newline.
	const preamble = 10
	pad := (64 - (preamble+len(header)+1)%64) % 64
	header += strings.Repeat(" ", pad) + "\n"

	out := []byte("\x93NUMPY\x01\x00")
	out = binary.LittleEndian.AppendUint16(out, uint16(len(header)))
	out = append(out, header...)
	if _, err := w.Write(out); err != nil {
		return err
	}
	return binary.Write(w, binary.LittleEndian, data)
}

func descr[T npyType]() string {
	var zero T
	switch any(zero).(type) {
	case float32:
		return "<f4"
	case uint32:
		return "<u4"
	case int32:
		return "<i4"
	default:
		return "|u1"
	}
}
