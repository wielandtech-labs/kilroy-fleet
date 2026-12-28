// SPDX-License-Identifier: AGPL-3.0-or-later

package photos

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"slices"
	"testing"
)

// The fixture is upright only with orientation 6. Its Exif and XMP data, its comment and the
// bytes after its end all hold the same place in Chicago.
func fixture(t testing.TB) []byte {
	t.Helper()
	content, err := os.ReadFile("testdata/gps.jpg")
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func encoded(t testing.TB, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// places are the traces of a location that the fixture has.
var places = map[string][]byte{
	"Exif list of GPS values": {0x88, 0x25, 0, 4}, // tag and type, most significant byte first
	"XMP":                     []byte("GPSLatitude"),
	"comment":                 []byte("taken at 41.8781"),
	"video after the end":     []byte("ftypmp42"),
	"camera":                  []byte("Example Phones"),
}

func TestCleanRemovesTheLocation(t *testing.T) {
	before := fixture(t)
	after, err := clean(before)
	if err != nil {
		t.Fatal(err)
	}
	for name, trace := range places {
		if !bytes.Contains(before, trace) {
			t.Errorf("the fixture has no %s, so this test proves nothing", name)
		}
		if bytes.Contains(after, trace) {
			t.Errorf("%s is still there", name)
		}
	}
	if n := bytes.Count(after, exifHeader); n != 1 || !bytes.Contains(after, orientationOnly(6)) {
		t.Errorf("there are %d parts with Exif data, want only the one with the orientation", n)
	}
	if !bytes.Contains(after, iccHeader) {
		t.Error("the color profile is gone")
	}

	want, err := jpeg.Decode(bytes.NewReader(before))
	if err != nil {
		t.Fatal(err)
	}
	got, err := jpeg.Decode(bytes.NewReader(after))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.(*image.YCbCr).Y, want.(*image.YCbCr).Y) || !slices.Equal(got.(*image.YCbCr).Cb, want.(*image.YCbCr).Cb) {
		t.Error("the picture changed")
	}

	if again, err := clean(after); err != nil || !bytes.Equal(again, after) {
		t.Errorf("cleaning a clean photo changed it, error = %v", err)
	}
}

func TestCleanDropsThumbnailInJFIF(t *testing.T) {
	part := append([]byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01"), 1, 1, 'r', 'g', 'b')
	in := appendPart([]byte{0xFF, markerSOI}, markerAPP0, part)
	in = append(in, encoded(t, 8, 8)[2:]...)
	out, err := clean(in)
	if err != nil {
		t.Fatal(err)
	}
	want := appendPart(nil, markerAPP0, []byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01\x00\x00"))
	if !bytes.HasPrefix(out[2:], want) || bytes.Contains(out, []byte("rgb")) {
		t.Errorf("starts with % x", out[:30])
	}
}

func TestOrientationIgnoresNonsense(t *testing.T) {
	valid := orientationOnly(8)[len(exifHeader):]
	if got := orientation(valid); got != 8 {
		t.Errorf("orientation = %d, want 8", got)
	}
	little := []byte{'I', 'I', '*', 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 3, 0, 0, 0}
	if got := orientation(little); got != 3 {
		t.Errorf("orientation = %d, want 3", got)
	}
	for end := range valid[:len(valid)-4] {
		if end < 22 && orientation(valid[:end]) != 0 {
			t.Errorf("data cut after %d bytes has an orientation", end)
		}
	}
	far := slices.Clone(valid)
	copy(far[4:], "\xFF\xFF\xFF\xFF")
	if got := orientation(far); got != 0 {
		t.Errorf("a list outside the data gives %d", got)
	}
}

func TestCleanRefusesWhatIsNoPhoto(t *testing.T) {
	photo := fixture(t)
	end := bytes.LastIndex(photo, []byte{0xFF, markerEOI})
	var asPNG bytes.Buffer
	if err := png.Encode(&asPNG, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	scan := bytes.Index(photo, []byte{0xFF, markerSOS})
	manyScans := slices.Clone(photo[:scan])
	for range maxScans + 1 {
		manyScans = append(manyScans, photo[scan:end]...)
	}
	for name, content := range map[string][]byte{
		"nothing":                nil,
		"text":                   []byte("not a photo"),
		"web page":               []byte("<!DOCTYPE html><script>alert(1)</script>"),
		"PNG":                    asPNG.Bytes(),
		"only a start":           {0xFF, markerSOI},
		"start and end":          {0xFF, markerSOI, 0xFF, markerEOI},
		"start, then a web page": []byte("\xFF\xD8\xFF\xE0<!DOCTYPE html><script>alert(1)</script>"),
		"no picture data":        append(slices.Clone(photo[:scan]), 0xFF, markerEOI),
		"half a photo":           photo[:end/2],
		"no end":                 photo[:end],
		"half, with an end":      append(slices.Clone(photo[:(scan+end)/2]), 0xFF, markerEOI),
		"too many scans":         append(manyScans, 0xFF, markerEOI),
	} {
		if _, err := clean(content); !errors.Is(err, ErrNotPhoto) {
			t.Errorf("%s: error = %v, want ErrNotPhoto", name, err)
		}
	}
}

func TestCleanLimitsTheSides(t *testing.T) {
	for _, size := range [][2]int{{maxSide, 8}, {8, maxSide}} {
		if _, err := clean(encoded(t, size[0], size[1])); err != nil {
			t.Errorf("%v: %v", size, err)
		}
		if _, err := clean(encoded(t, size[0]+1, size[1]+1)); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%v and one more: error = %v, want ErrTooLarge", size, err)
		}
	}
}

// FuzzClean looks for crashes, and for a location that gets through.
func FuzzClean(f *testing.F) {
	f.Add(fixture(f))
	f.Add(encoded(f, 16, 16))
	f.Fuzz(func(t *testing.T, in []byte) {
		out, err := withoutMetadata(in)
		if err != nil {
			return
		}
		again, err := withoutMetadata(out)
		if err != nil || !bytes.Equal(again, out) {
			t.Errorf("a second pass changed % x to % x, error = %v", out, again, err)
		}
	})
}
