// SPDX-License-Identifier: AGPL-3.0-or-later

package exports

import (
	"bytes"
	"strconv"
	"strings"
	"time"
	"unicode"

	"codeberg.org/go-pdf/fpdf"
	"github.com/google/uuid"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/text/unicode/norm"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// All in points, on US Letter paper.
const (
	pageWidth, pageHeight = 612., 792.
	margin                = 48.
	contentTop            = 66. // below the line at the top of each page
	contentBottom         = 738.
	labelWidth            = 132.
	gap                   = 8.
	indent                = 14.

	font = "Go"
	// pageCount stands for the number of pages until that is known. No text can have its
	// characters, which printable replaces.
	pageCount = "\ue000\ue001"
)

type style struct {
	weight string // "" or "B"
	size   float64
	line   float64 // from one line to the next
	gray   int
}

var (
	titleStyle   = style{"B", 17, 22, 0}
	sectionStyle = style{"B", 12, 16, 0}
	partStyle    = style{"B", 10, 14, 0}
	bodyStyle    = style{"", 9.5, 13, 0}
	labelStyle   = style{"", 9.5, 13, 90}
	smallStyle   = style{"", 8, 11, 90}
)

// writePDF draws the document. The same document always gives the same bytes.
func writePDF(d document) ([]byte, error) {
	file, _, err := draw(d, true)
	return file, err
}

func draw(d document, compress bool) ([]byte, *writer, error) {
	pdf := fpdf.NewCustom(&fpdf.InitType{UnitStr: "pt", Size: fpdf.SizeType{Wd: pageWidth, Ht: pageHeight}})
	pdf.SetCompression(compress)
	pdf.SetCatalogSort(true)
	pdf.SetCreationDate(d.latest().UTC())
	pdf.SetModificationDate(d.latest().UTC())
	pdf.SetMargins(margin, contentTop, margin)
	pdf.SetCellMargin(0)
	pdf.SetAutoPageBreak(false, 0) // the writer does that
	pdf.SetLang("en-US")
	pdf.AliasNbPages(pageCount)
	pdf.AddUTF8FontFromBytes(font, "", bytes.Clone(goregular.TTF))
	pdf.AddUTF8FontFromBytes(font, "B", bytes.Clone(gobold.TTF))
	glyphs, err := sfnt.Parse(goregular.TTF) // the bold one has the same characters
	if err != nil {
		return nil, nil, err
	}
	w := &writer{Fpdf: pdf, glyphs: glyphs, widths: map[string]map[rune]float64{"": {}, "B": {}}}
	if d.Span != nil {
		w.span(d)
	}
	for i, r := range d.Reports {
		w.report(d, i, r)
	}
	w.closing(d)
	var out bytes.Buffer
	err = pdf.Output(&out)
	return out.Bytes(), w, err
}

// writer puts text on pages. It keeps the place of the next line in y.
type writer struct {
	*fpdf.Fpdf
	glyphs   *sfnt.Font
	widths   map[string]map[rune]float64 // of each character at size 1, by weight
	header   string
	y        float64
	links    []int // to each report
	replaced bool  // a character could not be shown as it is
}

func (w *writer) newPage() {
	w.AddPage()
	w.y = contentTop
	header, footer := margin-14, pageHeight-36.
	w.put(smallStyle, margin, header, w.fit(smallStyle, w.header, pageWidth-2*margin-90))
	page := text("page", "number", strconv.Itoa(w.PageNo()), "count", pageCount)
	w.put(smallStyle, pageWidth-margin-70, header, page)
	w.put(smallStyle, margin, footer, text("footer"))
	w.SetDrawColor(190, 190, 190)
	w.SetLineWidth(0.5)
	w.Line(margin, header+13, pageWidth-margin, header+13)
}

// need starts a new page unless the current one has this much room.
func (w *writer) need(height float64) {
	if w.y+height > contentBottom {
		w.newPage()
	}
}

// put writes one line whose top is at y. The text must be printable.
func (w *writer) put(s style, x, y float64, line string) {
	width := w.width(s, line) // before SetFont, because it can set another size
	w.SetFont(font, s.weight, s.size)
	w.SetTextColor(s.gray, s.gray, s.gray)
	w.SetXY(x, y)
	w.CellFormat(width, s.line, line, "", 0, "L", false, 0, "")
}

func (w *writer) width(s style, line string) float64 {
	known, total := w.widths[s.weight], 0.
	for _, r := range line {
		width, ok := known[r]
		if !ok {
			w.SetFont(font, s.weight, 1000)
			width = w.GetStringWidth(string(r)) / 1000
			known[r] = width
		}
		total += width
	}
	return total * s.size
}

// wrap makes text printable and splits it into lines. A word that is wider than a line is cut.
func (w *writer) wrap(s style, text string, width float64) []string {
	var lines []string
	for paragraph := range strings.SplitSeq(strings.TrimSpace(w.printable(text)), "\n") {
		line, used := "", 0.
		space := w.width(s, " ")
		for word := range strings.FieldsSeq(paragraph) {
			long := w.width(s, word)
			if line != "" && used+space+long <= width {
				line, used = line+" "+word, used+space+long
				continue
			}
			if line != "" {
				lines = append(lines, line)
			}
			line, used = word, long
			for used > width {
				head, tail := w.cut(s, line, width)
				lines = append(lines, head)
				line, used = tail, w.width(s, tail)
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// cut returns as much of a word as fits, but at least one character, and the rest.
func (w *writer) cut(s style, word string, width float64) (head, tail string) {
	used := 0.
	for i, r := range word {
		if used += w.width(s, string(r)); used > width && i > 0 {
			return word[:i], word[i:]
		}
	}
	return word, ""
}

// fit shortens a text to one line.
func (w *writer) fit(s style, text string, width float64) string {
	lines := w.wrap(s, strings.ReplaceAll(text, "\n", " "), width)
	if len(lines) == 1 {
		return lines[0]
	}
	head, _ := w.cut(s, lines[0], width-w.width(s, "…"))
	return head + "…"
}

// printable returns text with only characters that the font has. It has those of most languages
// with Latin letters, and of Greek and Cyrillic. Accents that it lacks are left out.
func (w *writer) printable(text string) string {
	var out strings.Builder
	var buffer sfnt.Buffer
	has := func(r rune) bool {
		glyph, err := w.glyphs.GlyphIndex(&buffer, r)
		return err == nil && glyph != 0
	}
	for _, r := range norm.NFC.String(strings.ReplaceAll(text, "\r\n", "\n")) {
		switch {
		case r == '\n' || r == '\r':
			out.WriteByte('\n')
		case unicode.IsSpace(r):
			out.WriteByte(' ')
		case unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Cc, r): // they show nothing
		case !unicode.Is(unicode.Co, r) && has(r):
			out.WriteRune(r)
		default:
			w.replaced = true
			base := []rune(norm.NFD.String(string(r)))[0]
			switch {
			case unicode.Is(unicode.M, r): // an accent of the letter before
			case base != r && has(base):
				out.WriteRune(base)
			default:
				out.WriteByte('?')
			}
		}
	}
	return out.String()
}

// paragraph writes text from x to the right margin.
func (w *writer) paragraph(s style, x float64, text string) {
	for _, line := range w.wrap(s, text, pageWidth-margin-x) {
		w.need(s.line)
		w.put(s, x, w.y, line)
		w.y += s.line
	}
}

// row writes a label with a value beside it. Either can take several lines, and pages.
func (w *writer) row(x float64, label, value string) {
	w.columns(x, labelWidth, labelStyle, label, value)
}

func (w *writer) columns(x, leftWidth float64, leftStyle style, left, right string) {
	start := x + leftWidth + gap
	lefts, rights := w.wrap(leftStyle, left, leftWidth), w.wrap(bodyStyle, right, pageWidth-margin-start)
	for i := range max(len(lefts), len(rights)) {
		w.need(bodyStyle.line)
		if i < len(lefts) {
			w.put(leftStyle, x, w.y, lefts[i])
		}
		if i < len(rights) {
			w.put(bodyStyle, start, w.y, rights[i])
		}
		w.y += bodyStyle.line
	}
	w.y++
}

// section starts a part of a report and says what it is a record of.
func (w *writer) section(title string, federal bool) {
	w.y += 10
	w.need(sectionStyle.line + 4 + 3*bodyStyle.line) // never alone at the end of a page
	w.put(sectionStyle, margin, w.y, title)
	mark := text("part.policy")
	if federal {
		mark = text("part.federal")
	}
	s := style{"B", 8, 12, 60}
	width := w.width(s, mark)
	w.SetDrawColor(120, 120, 120)
	w.Rect(pageWidth-margin-width-10, w.y+1, width+10, 14, "D")
	w.put(s, pageWidth-margin-width-5, w.y+2, mark)
	w.y += sectionStyle.line + 4
}

func (w *writer) part(x float64, title string) {
	w.y += 4
	w.need(partStyle.line + 2*bodyStyle.line)
	w.paragraph(partStyle, x, title)
}

// box writes a paragraph with a title and a line at its left. It must fit on a page.
func (w *writer) box(title string, paragraphs ...string) {
	const x = margin + 10
	var lines []string
	for _, p := range paragraphs {
		lines = append(lines, w.wrap(bodyStyle, p, pageWidth-margin-x)...)
	}
	height := partStyle.line + float64(len(lines))*bodyStyle.line
	w.need(height)
	w.SetFillColor(120, 120, 120)
	w.Rect(margin, w.y, 2, height, "F")
	w.put(partStyle, x, w.y, title)
	w.y += partStyle.line
	for _, line := range lines {
		w.put(bodyStyle, x, w.y, line)
		w.y += bodyStyle.line
	}
	w.y += 4
}

// span writes the first page of an export of a vehicle.
func (w *writer) span(d document) {
	title := text("span.title", "unit", d.Span.Vehicle.UnitNumber)
	w.SetTitle(title, true)
	w.header = d.Org
	w.newPage()
	w.paragraph(titleStyle, margin, title)
	w.y += 6
	w.row(margin, text("inspection.org"), d.Org)
	w.vehicle(d.Span.Vehicle)
	w.row(margin, text("span.days"), text("span.range", "from", day(d.Span.From), "to", day(d.Span.To)))
	w.row(margin, text("span.count"), strconv.Itoa(len(d.Reports)))
	w.y += 6
	w.box(text("basis.title"), text("span.basis"), text("basis.limits"))
	w.box(text("span.missing_title"), text("span.missing"))
	w.part(margin, text("span.list"))
	if len(d.Reports) == 0 {
		w.paragraph(bodyStyle, margin, text("span.none"))
	}
	for _, r := range d.Reports {
		w.need(bodyStyle.line)
		page, top := w.PageNo(), w.y
		w.row(margin, r.CompletedAt.In(r.Zone).Format(text("format.short")), text("span.entry",
			"inspection", text("inspection_type."+string(r.InspectionType)), "driver", d.history.name(r.driver(), r.CompletedAt), "result", result(r)))
		link := w.AddLink()
		w.links = append(w.links, link)
		if w.PageNo() == page {
			w.Link(margin, top, pageWidth-2*margin, w.y-top, link)
		}
	}
}

func result(r report) string {
	if len(r.Defects) == 0 {
		return text("result.none")
	}
	return counted("result", len(r.Defects))
}

func (w *writer) vehicle(v values) {
	for _, field := range [][2]string{
		{"unit", v.UnitNumber}, {"vin", v.VIN}, {"serial_number", v.SerialNumber}, {"plate", v.Plate},
	} {
		if field[1] != "" {
			w.row(margin, text("vehicle."+field[0]), field[1])
		}
	}
}

func (w *writer) report(d document, i int, r report) {
	federal := r.isFederal()
	inspection := text("inspection_type." + string(r.InspectionType))
	title := text("title", "inspection", inspection, "unit", r.Vehicle.UnitNumber)
	w.header = title + ", " + localTime(r.CompletedAt, r.Zone)
	w.newPage()
	if d.Span == nil {
		w.SetTitle(title, true)
	} else {
		w.SetLink(w.links[i], 0, -1)
		w.SetFont(font, "", bodyStyle.size) // which says how the bookmark is encoded
		w.Bookmark(w.printable(localTime(r.CompletedAt, r.Zone)+", "+inspection), 0, 0)
	}
	w.paragraph(titleStyle, margin, title)
	w.y += 6
	basis := ""
	switch {
	case federal:
		basis = text("basis.federal", "federal", text("part.federal"), "policy", text("part.policy"))
	case r.Template.RuleSet != api.RuleSetFmcsa396 || r.InspectionType == api.InspectionTypePreShift:
		basis = text("basis.other")
	case r.InspectionType == api.InspectionTypePreTrip:
		basis = text("basis.pre_trip")
	default:
		basis = text("basis.no_defects")
	}
	w.box(text("basis.title"), basis, text("basis.limits"))

	w.section(text("vehicle.title"), federal)
	w.vehicle(r.Vehicle)
	w.row(margin, text("vehicle.type"), r.Type)
	w.row(margin, text("vehicle.site"), r.Site)

	w.section(text("inspection.title"), federal)
	w.row(margin, text("inspection.org"), d.Org)
	w.row(margin, text("inspection.driver"), d.history.name(r.driver(), r.CompletedAt))
	w.row(margin, text("inspection.completed"), both(r.CompletedAt, r.Zone))
	w.row(margin, text("inspection.received"), both(r.ReceivedAt, r.Zone))
	w.row(margin, text("inspection.result"), result(r))
	w.row(margin, text("inspection.template"), text("inspection.template_version",
		"type", r.Type, "inspection", inspection, "number", strconv.Itoa(int(r.Template.Number))))
	w.row(margin, text("inspection.id"), r.Record.Id.String())

	w.section(text("defects.title"), federal)
	if len(r.Defects) == 0 {
		w.paragraph(bodyStyle, margin, text("defects.none"))
	}
	for n, found := range r.Defects {
		w.defect(d, r, n+1, found)
	}

	w.section(text("signature.title"), federal)
	s := r.Record.Signature
	w.row(margin, text("signature.signer"), d.history.name(s.SignerId, r.CompletedAt))
	w.row(margin, text("signature.statement"), s.Statement)
	w.row(margin, text("signature.time"), both(r.CompletedAt, r.Zone))
	w.row(margin, text("signature.phone_time"), utcTime(s.SignedAt))
	w.hash(margin, r.RecordSHA256, r.Matches)

	w.section(text("amendments.title"), federal)
	if len(r.Amendments) == 0 {
		w.paragraph(bodyStyle, margin, text("amendments.none"))
	}
	for _, a := range r.Amendments {
		w.part(margin, text("amendments.by", "name", d.history.name(a.AuthorID, a.CreatedAt), "time", both(a.CreatedAt, r.Zone)))
		w.paragraph(bodyStyle, margin, a.Text)
	}

	w.section(text("review.title"), federal)
	if len(r.Reviews) == 0 {
		w.paragraph(bodyStyle, margin, text("review.none"))
	}
	for _, v := range r.Reviews {
		w.review(d, r, v)
	}

	w.section(text("zones.title"), false)
	w.paragraph(smallStyle, margin, text("zones.text"))
	w.row(margin, text("zones.level"), level(r.Level))
	w.zones(r)
}

func (w *writer) hash(x float64, hash string, matches bool) {
	check := "signature.differs"
	if matches {
		check = "signature.matches"
	}
	w.row(x, text("signature.hash"), hash+"\n"+text(check))
}

func (w *writer) defect(d document, r report, n int, f defect) {
	const x = margin + indent
	w.part(margin, text("defects.name", "number", strconv.Itoa(n), "zone", f.Zone, "component", f.Component))
	w.row(x, text("defects.note"), f.Report.Note)
	if len(f.Report.PhotoIds) > 0 {
		w.row(x, text("defects.photos"), counted("photos", len(f.Report.PhotoIds)))
	}
	if reason := f.Report.NoPhotoReason; reason != nil {
		w.row(x, text("defects.photos"), text("no_photo."+string(*reason)))
	}
	w.row(x, text("defects.severity"), text("severity."+string(f.Tracked.Severity)))
	w.row(x, text("defects.status"), text("status."+string(f.Tracked.Status)))
	if f.Tracked.ID != f.Report.Id { // it was added to a defect that was there already
		w.row(x, text("defects.first"), text("defects.first_text", "time", localTime(f.Tracked.ReportedAt, r.Zone)))
	}
	w.row(x, text("defects.id"), f.Tracked.ID.String())
	for i, e := range f.Tracked.Events {
		label := ""
		if i == 0 {
			label = text("defects.history")
		}
		w.row(x, label, localTime(e.At, r.Zone)+": "+d.describe(e))
	}
	if len(f.Tracked.Certifications) == 0 {
		w.row(x, text("certification.title"), text("certification.none"))
	}
	for i, c := range f.Tracked.Certifications {
		w.part(x, text("certification.title"))
		w.row(x, text("certification.kind"), text("certification."+string(c.Kind)))
		if c.Reason != nil {
			w.row(x, text("certification.reason"), *c.Reason)
		}
		if !f.counts(i) {
			w.row(x, "", text("certification.reopened"))
		}
		w.signed(x, d, r, c.SignerID, c.SignedAt, c.Statement)
		w.hash(x, c.RecordSHA256, f.Matches[i])
	}
	w.y += 4
}

func (w *writer) signed(x float64, d document, r report, who uuid.UUID, at time.Time, statement string) {
	w.row(x, text("signature.signer"), d.history.name(who, at))
	w.row(x, text("signature.statement"), statement)
	w.row(x, text("signature.time"), both(at, r.Zone))
}

func (w *writer) review(d document, r report, v review) {
	const x = margin + indent
	w.part(margin, text("amendments.by", "name", d.history.name(v.Record.SignerId, v.ReviewedAt), "time", localTime(v.ReviewedAt, r.Zone)))
	w.signed(x, d, r, v.Record.SignerId, v.ReviewedAt, v.Record.Statement)
	w.row(x, text("signature.phone_time"), utcTime(v.Record.SignedAt))
	var shown []string
	others := len(v.Record.Defects)
	for n, f := range r.Defects {
		for _, reviewed := range v.Record.Defects {
			if reviewed.Id == f.Tracked.ID {
				shown = append(shown, text("defects.name", "number", strconv.Itoa(n+1), "zone", f.Zone, "component", f.Component))
				others--
			}
		}
	}
	if others > 0 {
		shown = append(shown, counted("review.others", others))
	}
	if len(shown) == 0 {
		shown = append(shown, text("review.no_defects"))
	}
	w.row(x, text("review.defects"), strings.Join(shown, "\n"))
	if len(r.Amendments) > 0 {
		w.row(x, text("review.amendments"), strconv.Itoa(len(v.Record.AmendmentIds)))
	}
	w.row(x, text("review.synced"), both(v.Record.FleetSyncedAt, r.Zone))
	w.hash(x, v.RecordSHA256, v.Matches)
}

func (w *writer) zones(r report) {
	const x = margin + indent
	for _, z := range r.Template.Content.Zones {
		w.part(margin, z.Name)
		scanned := false
		for i, scan := range r.Record.Scans {
			if scan.ZoneId != z.ID {
				continue
			}
			scanned = true
			v := r.Verdicts[i]
			lines := []string{
				text("method."+string(scan.Method)) + ", " + localTime(v.ScannedAt, r.Zone) + ": " + text("verdict."+string(v.Verdict)),
			}
			for _, reason := range v.Reasons {
				lines = append(lines, text("reason."+reason))
			}
			for _, flag := range v.Flags {
				lines = append(lines, text("flag."+flag))
			}
			if len(scan.PhotoIds) > 0 {
				lines = append(lines, counted("photos", len(scan.PhotoIds)))
			}
			w.row(x, text("zones.scan"), strings.Join(lines, "\n"))
		}
		if !scanned {
			state := "zones.no_scan"
			if z.RequiresScan {
				state = "zones.not_scanned"
			}
			w.row(x, text("zones.scan"), text(state))
		}
		for _, c := range z.Components {
			w.columns(x, 360, bodyStyle, c.Name, text("answer."+string(r.answer(c).Result)))
		}
	}
}

// closing ends the document with what a reader has to know about all of it.
func (w *writer) closing(d document) {
	w.y += 14
	w.paragraph(smallStyle, margin, text("latest", "time", utcTime(d.latest())))
	if w.replaced {
		w.paragraph(smallStyle, margin, text("replaced"))
	}
}
