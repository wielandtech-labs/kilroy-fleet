// SPDX-License-Identifier: AGPL-3.0-or-later

package photos

import (
	"bytes"
	"encoding/binary"
	"image/jpeg"
	"slices"
)

const (
	// maxSide limits the memory that a small file can take up once it is decoded.
	maxSide = 2048 // pixels
	// maxScans limits the time to decode one. Cameras and image libraries use at most about 10.
	maxScans = 100
)

// The markers of a JPEG that matter here. Each comes after a byte 0xFF.
const (
	markerRST0  = 0xD0
	markerRST7  = 0xD7
	markerSOI   = 0xD8
	markerEOI   = 0xD9
	markerSOS   = 0xDA
	markerAPP0  = 0xE0
	markerAPP1  = 0xE1
	markerAPP2  = 0xE2
	markerAPP14 = 0xEE
	markerAPP15 = 0xEF
	markerCOM   = 0xFE
)

var (
	jfifHeader  = []byte("JFIF\x00")
	exifHeader  = []byte("Exif\x00\x00")
	iccHeader   = []byte("ICC_PROFILE\x00")
	adobeHeader = []byte("Adobe")
)

// clean returns a photo without its metadata, such as the location, the camera and any
// thumbnail. The picture itself is not encoded again. Only what is needed to show it correctly
// stays: which side is up, and the colors. It returns ErrNotPhoto if content is not a complete
// JPEG.
func clean(content []byte) ([]byte, error) {
	out, err := withoutMetadata(content)
	if err != nil {
		return nil, err
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		return nil, ErrNotPhoto
	}
	if max(size.Width, size.Height) > maxSide {
		return nil, ErrTooLarge
	}
	// Decoding what is stored also shows that nothing it needs was removed.
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		return nil, ErrNotPhoto
	}
	return out, nil
}

// withoutMetadata copies the parts of a JPEG that are not metadata. It drops everything after
// the end of the picture, where some phones put a second picture or a video.
func withoutMetadata(in []byte) ([]byte, error) {
	if !bytes.HasPrefix(in, []byte{0xFF, markerSOI}) {
		return nil, ErrNotPhoto
	}
	out := append(make([]byte, 0, len(in)), 0xFF, markerSOI)
	scans, oriented := 0, false
	for rest := in[2:]; ; {
		// Other programs ignore bytes between two parts, so these do not count as an error.
		start := bytes.IndexByte(rest, 0xFF)
		if start < 0 {
			return nil, ErrNotPhoto
		}
		rest = rest[start:]
		for len(rest) > 0 && rest[0] == 0xFF { // any number of them is allowed
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return nil, ErrNotPhoto
		}
		marker := rest[0]
		rest = rest[1:]
		if marker == 0 || marker >= markerRST0 && marker <= markerRST7 {
			continue
		}
		if marker == markerEOI {
			return append(out, 0xFF, markerEOI), nil
		}

		if len(rest) < 2 {
			return nil, ErrNotPhoto
		}
		length := int(binary.BigEndian.Uint16(rest)) // which counts its own two bytes
		if length < 2 || length > len(rest) {
			return nil, ErrNotPhoto
		}
		data := rest[2:length]
		rest = rest[length:]

		switch {
		case marker == markerAPP1 && bytes.HasPrefix(data, exifHeader) && !oriented:
			if o := orientation(data[len(exifHeader):]); o > 1 {
				out = appendPart(out, markerAPP1, orientationOnly(o))
				oriented = true
			}
			continue
		case marker == markerAPP0 && bytes.HasPrefix(data, jfifHeader) && len(data) >= 14:
			data = append(slices.Clone(data[:12]), 0, 0) // the size of the thumbnail
		case marker == markerAPP2 && bytes.HasPrefix(data, iccHeader):
		case marker == markerAPP14 && bytes.HasPrefix(data, adobeHeader) && len(data) >= 12:
			data = data[:12]
		case marker >= markerAPP0 && marker <= markerAPP15, marker == markerCOM:
			continue
		}
		out = appendPart(out, marker, data)

		if marker == markerSOS {
			if scans++; scans > maxScans {
				return nil, ErrNotPhoto
			}
			end := scanEnd(rest)
			out = append(out, rest[:end]...)
			rest = rest[end:]
		}
	}
}

func appendPart(out []byte, marker byte, data []byte) []byte {
	out = append(out, 0xFF, marker)
	out = binary.BigEndian.AppendUint16(out, uint16(len(data)+2)) //nolint:gosec // never longer than what was read
	return append(out, data...)
}

// scanEnd returns where the picture data at the start of b ends, which is at the next marker
// that is not part of it.
func scanEnd(b []byte) int {
	for i := 0; i+1 < len(b); i++ {
		if b[i] == 0xFF && b[i+1] != 0 && b[i+1] != 0xFF && (b[i+1] < markerRST0 || b[i+1] > markerRST7) {
			return i
		}
	}
	return len(b)
}

const (
	tagOrientation = 0x0112
	typeShort      = 3
)

// orientation reads which side is up from Exif data, as a number from 1 to 8. It returns 0 if
// the data does not say.
func orientation(tiff []byte) byte {
	if len(tiff) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(tiff[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return 0
	}
	offset := uint64(order.Uint32(tiff[4:]))
	if offset+2 > uint64(len(tiff)) {
		return 0
	}
	entries := tiff[offset+2:]
	for range order.Uint16(tiff[offset:]) {
		if len(entries) < 12 {
			return 0
		}
		if order.Uint16(entries) == tagOrientation && order.Uint16(entries[2:]) == typeShort {
			if o := order.Uint16(entries[8:]); o <= 8 {
				return byte(o)
			}
			return 0
		}
		entries = entries[12:]
	}
	return 0
}

// orientationOnly returns Exif data that says which side is up, and nothing else.
func orientationOnly(o byte) []byte {
	return append(slices.Clone(exifHeader),
		'M', 'M', 0, '*', 0, 0, 0, 8, // the list starts right after this
		0, 1, // one entry
		tagOrientation>>8, tagOrientation&0xFF, 0, typeShort, 0, 0, 0, 1, 0, o, 0, 0,
		0, 0, 0, 0, // no more lists
	)
}
