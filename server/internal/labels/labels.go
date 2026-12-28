// SPDX-License-Identifier: AGPL-3.0-or-later

// Package labels draws sheets of tag labels as a PDF.
package labels

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"

	"codeberg.org/go-pdf/fpdf"
	"github.com/boombuler/barcode/qr"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/sfnt"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// Label is what to print for one tag. The unit and zone are empty if the tag is in no zone.
type Label struct {
	Address  string // the text of the QR code
	PublicID string
	Unit     string
	Zone     string
}

// sheet is a page of labels, measured in inches.
type sheet struct {
	columns, rows  int
	width, height  float64 // of a label
	left, top      float64 // the corner of the first label
	pitchX, pitchY float64 // from one label to the next
}

const pageWidth, pageHeight = 8.5, 11 // US Letter

// To add a size, add it here and to LabelSize in the API. Labels that are at least 1.5 times
// as wide as high have their text beside the code, others below it.
var sheets = map[api.LabelSize]sheet{
	// Avery 22806 and others like it.
	api.LabelSizeSquare2in: {columns: 3, rows: 4, width: 2, height: 2, left: 0.625, top: 0.625, pitchX: 2.625, pitchY: 7.75 / 3},
	// Avery 5163 and others like it.
	api.LabelSizeWide2x4in: {columns: 2, rows: 5, width: 4, height: 2, left: 0.15625, top: 0.5, pitchX: 4.1875, pitchY: 2},
}

const (
	margin    = 0.1  // inches inside the edge of a label, because printers shift the page a little
	quietZone = 4    // modules of white that a QR code needs around it
	font      = "Go" // the only one, embedded in the file
	minPoints = 7
	ellipsis  = "…"
)

// Write draws the labels on as many pages as they need.
func Write(w io.Writer, size api.LabelSize, all []Label, now time.Time) error {
	return write(w, size, all, now, true)
}

func write(w io.Writer, size api.LabelSize, all []Label, now time.Time, compress bool) error {
	s, ok := sheets[size]
	if !ok {
		return fmt.Errorf("no sheet for label size %q", size)
	}
	pdf := fpdf.NewCustom(&fpdf.InitType{UnitStr: "in", Size: fpdf.SizeType{Wd: pageWidth, Ht: pageHeight}})
	pdf.SetCompression(compress)
	pdf.SetCreationDate(now)
	pdf.SetModificationDate(now)
	pdf.SetMargins(0, 0, 0)
	pdf.SetCellMargin(0)
	pdf.SetAutoPageBreak(false, 0)
	pdf.AddUTF8FontFromBytes(font, "", bytes.Clone(gobold.TTF))
	glyphs, err := sfnt.Parse(gobold.TTF)
	if err != nil {
		return err
	}
	p := printer{pdf: pdf, glyphs: glyphs}

	for i, label := range all {
		place := i % (s.columns * s.rows)
		if place == 0 {
			pdf.AddPage()
		}
		x := s.left + float64(place%s.columns)*s.pitchX
		y := s.top + float64(place/s.columns)*s.pitchY
		if err := p.label(label, x, y, s.width, s.height); err != nil {
			return err
		}
	}
	return pdf.Output(w)
}

type printer struct {
	pdf    *fpdf.Fpdf
	glyphs *sfnt.Font
}

func (p printer) label(l Label, x, y, width, height float64) error {
	code := l.PublicID[:4] + " " + l.PublicID[4:8] // enough to tell labels apart
	if width >= 1.5*height {
		side := height - 2*margin
		if err := p.qr(l.Address, x+margin, y+margin, side); err != nil {
			return err
		}
		left, space := x+margin+side, width-2*margin-side
		p.line(l.Unit, left, y+0.35, space, 30)
		p.line(l.Zone, left, y+0.9, space, 18)
		p.line(code, left, y+1.5, space, 10)
		return nil
	}
	const text = 0.55 // the height of three lines
	side := height - margin - text
	if err := p.qr(l.Address, x+(width-side)/2, y+margin/2, side); err != nil {
		return err
	}
	left, top, space := x+margin, y+height-margin/2-text, width-2*margin
	p.line(l.Unit, left, top, space, 15)
	p.line(l.Zone, left, top+0.21, space, 11)
	p.line(code, left, top+0.38, space, 8)
	return nil
}

// line writes centered text, as large as fits, up to the given size. The top is that of the
// line at full size.
func (p printer) line(text string, x, top, width, points float64) {
	if text == "" {
		return
	}
	text = p.printable(text)
	height := points / 72 * 1.1
	p.pdf.SetFont(font, "", points)
	if natural := p.pdf.GetStringWidth(text); natural > width {
		p.pdf.SetFontSize(max(minPoints, points*width/natural*0.99))
	}
	if p.pdf.GetStringWidth(text) > width {
		runes := []rune(text)
		for len(runes) > 0 && p.pdf.GetStringWidth(string(runes)+ellipsis) > width {
			runes = runes[:len(runes)-1]
		}
		text = string(runes) + ellipsis
	}
	p.pdf.SetXY(x, top)
	p.pdf.CellFormat(width, height, text, "", 0, "CM", false, 0, "")
}

// printable replaces the characters that the font lacks. It has those of Latin, Greek and
// Cyrillic.
func (p printer) printable(text string) string {
	var buffer sfnt.Buffer
	return strings.Map(func(r rune) rune {
		if glyph, err := p.glyphs.GlyphIndex(&buffer, r); err != nil || glyph == 0 {
			return '?'
		}
		return r
	}, text)
}

// qr draws a code in a square that includes the white around it.
func (p printer) qr(text string, x, y, side float64) error {
	code, err := qr.Encode(text, qr.M, qr.Unicode)
	if err != nil {
		return fmt.Errorf("make a QR code: %w", err)
	}
	size := code.Bounds().Dx()
	dark := func(column, row int) bool {
		if column >= size {
			return false
		}
		r, _, _, _ := code.At(column, row).RGBA()
		return r == 0
	}
	const points = 72 // to an inch, and PDF counts them from the bottom of the page
	module := side * points / float64(size+2*quietZone)
	left := x*points + quietZone*module
	top := (pageHeight-y)*points - quietZone*module
	// One path for the whole code, because separate shapes can show thin gaps between them.
	var path strings.Builder
	for row := range size {
		for column := 0; column < size; column++ {
			start := column
			for dark(column, row) {
				column++
			}
			if column > start {
				fmt.Fprintf(&path, "%.3f %.3f %.3f %.3f re\n",
					left+float64(start)*module, top-float64(row+1)*module, float64(column-start)*module, module)
			}
		}
	}
	p.pdf.RawWriteStr(path.String() + "f")
	return nil
}
