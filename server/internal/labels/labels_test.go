// SPDX-License-Identifier: AGPL-3.0-or-later

package labels

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

var now = time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)

func sample(n int) []Label {
	all := make([]Label, n)
	for i := range all {
		id := strings.Repeat("abcdefgh", 3) + fmt.Sprintf("%c%c", 'a'+i/26, 'a'+i%26)
		all[i] = Label{Address: "https://kilroy.example.com/t/" + id, PublicID: id, Unit: fmt.Sprintf("T-%d", i+1), Zone: "Rear and coupling"}
	}
	return all
}

var (
	pageStart = regexp.MustCompile(`(?s)stream\n(.*?)endstream`)
	rectangle = regexp.MustCompile(`(?m)^([\d.]+) ([\d.]+) ([\d.]+) ([\d.]+) re$`)
)

// pages draws the codes of each page as an image of 300 dots to an inch.
func pages(t *testing.T, size api.LabelSize, all []Label) []*image.Gray {
	t.Helper()
	const dots = 300. / 72
	var out bytes.Buffer
	if err := write(&out, size, all, now, false); err != nil {
		t.Fatal(err)
	}
	var found []*image.Gray
	for _, stream := range pageStart.FindAllSubmatch(out.Bytes(), -1) {
		rectangles := rectangle.FindAllSubmatch(stream[1], -1)
		if len(rectangles) == 0 {
			continue // a font
		}
		page := image.NewGray(image.Rect(0, 0, pageWidth*300, pageHeight*300))
		draw.Draw(page, page.Rect, image.White, image.Point{}, draw.Src)
		for _, r := range rectangles {
			var v [4]float64
			for i := range v {
				v[i], _ = strconv.ParseFloat(string(r[i+1]), 64)
			}
			bottom := pageHeight*300 - v[1]*dots
			area := image.Rect(int(v[0]*dots+.5), int(bottom-v[3]*dots+.5), int((v[0]+v[2])*dots+.5), int(bottom+.5))
			draw.Draw(page, area, image.NewUniform(color.Black), image.Point{}, draw.Src)
		}
		found = append(found, page)
	}
	return found
}

// Reads back every code from where its label is on the sheet.
func TestCodesAreReadableAndInOrder(t *testing.T) {
	for size, s := range sheets {
		t.Run(string(size), func(t *testing.T) {
			perPage := s.columns * s.rows
			all := sample(perPage + 1)
			drawn := pages(t, size, all)
			if len(drawn) != 2 {
				t.Fatalf("%d pages, want 2", len(drawn))
			}
			for i, label := range all {
				place := i % perPage
				x, y := s.left+float64(place%s.columns)*s.pitchX, s.top+float64(place/s.columns)*s.pitchY
				area := image.Rect(int(x*300), int(y*300), int((x+s.width)*300), int((y+s.height)*300))
				bitmap, err := gozxing.NewBinaryBitmapFromImage(drawn[i/perPage].SubImage(area))
				if err != nil {
					t.Fatal(err)
				}
				got, err := qrcode.NewQRCodeReader().Decode(bitmap, nil)
				if err != nil {
					t.Fatalf("label %d: %v", i, err)
				}
				if got.GetText() != label.Address {
					t.Errorf("label %d holds %q, want %q", i, got.GetText(), label.Address)
				}
			}
		})
	}
}

func TestEverySizeFitsItsPage(t *testing.T) {
	for _, size := range []api.LabelSize{api.LabelSizeSquare2in, api.LabelSizeWide2x4in} {
		s, ok := sheets[size]
		if !ok {
			t.Errorf("%s has no sheet", size)
		}
		right := s.left + float64(s.columns-1)*s.pitchX + s.width
		bottom := s.top + float64(s.rows-1)*s.pitchY + s.height
		if s.pitchX < s.width || s.pitchY < s.height || right > pageWidth || bottom > pageHeight {
			t.Errorf("%s does not fit: %+v", size, s)
		}
	}
	if len(sheets) != 2 {
		t.Error("a size is missing from this test")
	}
	if err := Write(&bytes.Buffer{}, "tiny", sample(1), now); err == nil {
		t.Error("an unknown size gives no error")
	}
}

func TestUnusualText(t *testing.T) {
	all := sample(5)
	all[0].Unit, all[0].Zone = "", ""
	all[1].Unit = strings.Repeat("Long unit number ", 12)
	all[2].Unit, all[2].Zone = "ТЯГАЧ-7", "Räder & Bremsen (links)"
	all[3].Unit, all[3].Zone = "卡车 🚛", `\) Tj`
	all[4].Zone = strings.Repeat("Ω", 200)
	for size := range sheets {
		var out bytes.Buffer
		if err := Write(&out, size, all, now); err != nil {
			t.Errorf("%s: %v", size, err)
		}
		if !slices.Equal(out.Bytes()[:5], []byte("%PDF-")) {
			t.Errorf("%s: not a PDF", size)
		}
	}
}
