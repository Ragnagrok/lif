// Package pdf writes documents of text and tables, as an invoice or an order of
// payment is: A4, in the two fonts that every reader has, so that nothing goes inside.
package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strconv"
	"strings"
)

// In points, of which there are 72 in an inch.
const (
	paperW, paperH = 595.28, 841.89
	margin         = 56.0
	inner          = paperW - 2*margin
	bottom         = 64.0
)

type font struct {
	name   string // as the pages call it
	widths *[224]int
}

var (
	plain  = font{"F1", &regular}
	strong = font{"F2", &bold}
)

// What is left of the paper from here: y goes down from the top.
type paper struct {
	pages []*bytes.Buffer
	y     float64
	heads func() // what a table says again at the top of each page
}

func (p *paper) page() *bytes.Buffer { return p.pages[len(p.pages)-1] }

func (p *paper) turn() {
	p.pages = append(p.pages, &bytes.Buffer{})
	p.y = margin
	if p.heads != nil {
		p.heads()
	}
}

// room leaves as much below, in another page if it is not in this one.
func (p *paper) room(h float64) {
	if p.y+h > paperH-bottom {
		p.turn()
	}
}

// text writes a line whose upper side is at y. gray is 0 for black.
func (p *paper) text(f font, size, x, y, gray float64, s string) {
	fmt.Fprintf(p.page(), "BT %.2f g /%s %.1f Tf %.2f %.2f Td (%s) Tj ET\n", gray, f.name, size, x, paperH-y-size, escaped(s))
}

func (p *paper) line(x1, x2, y, gray float64) {
	fmt.Fprintf(p.page(), "%.2f G 0.6 w %.2f %.2f m %.2f %.2f l S\n", gray, x1, paperH-y, x2, paperH-y)
}

func (f font) width(size float64, s string) float64 {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= 32 {
			n += f.widths[s[i]-32]
		}
	}
	return float64(n) * size / 1000
}

// wrap is the text in lines that fit. A word that is longer than a line is cut.
func (f font) wrap(size, w float64, s string) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			for f.width(size, word) > w {
				if line != "" {
					lines, line = append(lines, line), ""
				}
				n := 1
				for f.width(size, word[:n+1]) <= w {
					n++
				}
				lines, word = append(lines, word[:n]), word[n:]
			}
			switch {
			case line == "":
				line = word
			case f.width(size, line+" "+word) <= w:
				line += " " + word
			default:
				lines, line = append(lines, line), word
			}
		}
		lines = append(lines, line)
	}
	return lines
}

func (p *paper) paragraph(f font, size, gray float64, s string) {
	for _, l := range f.wrap(size, inner, s) {
		p.room(size * 1.4)
		p.text(f, size, margin, p.y, gray, l)
		p.y += size * 1.4
	}
}

type column struct {
	x, w  float64
	right bool
	head  string
}

// row writes the cells of a table, each in as many lines as it needs, and does not
// leave one in two pages.
func (p *paper) row(f font, size, gray float64, cols []column, cells []string) {
	lines, most := make([][]string, len(cols)), 1
	for i, c := range cols {
		if i < len(cells) {
			lines[i] = f.wrap(size, c.w-8, cells[i])
			most = max(most, len(lines[i]))
		}
	}
	// a cell that no page can hold is cut at what one holds
	if whole := int((paperH - bottom - margin - 60) / (size * 1.3)); most > whole {
		most = whole
	}
	h := float64(most)*size*1.3 + 8
	p.room(h)
	for i, c := range cols {
		for k, l := range lines[i] {
			if k == most {
				break
			}
			x := c.x
			if c.right {
				x = c.x + c.w - f.width(size, l)
			}
			p.text(f, size, x, p.y+4+float64(k)*size*1.3, gray, l)
		}
	}
	p.y += h
}

// Write is a document of these parts. Each says first what it is: title, heading, text,
// small, space, rule; facts, with a name and a value in turn; sums, the same at the
// right, of which the last is the one that counts; columns, with how wide each is among
// them, l or r, and its heading; and row, of the columns before it.
func Write(title string, parts [][]string) []byte {
	p := &paper{}
	p.turn()
	var cols []column
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		args := make([]string, len(part)-1)
		for i, a := range part[1:] {
			args[i] = ansi(a)
		}
		one := strings.Join(args, " ")
		if part[0] != "row" {
			p.heads = nil
		}
		switch part[0] {
		case "title":
			p.paragraph(strong, 20, 0, one)
			p.y += 4
		case "heading":
			p.room(60)
			p.y += 12
			p.paragraph(strong, 12, 0, one)
			p.y += 2
		case "text":
			p.paragraph(plain, 10, 0, one)
			p.y += 4
		case "small":
			p.paragraph(plain, 8.5, 0.35, one)
			p.y += 3
		case "space":
			p.y += 14
		case "rule":
			p.room(12)
			p.line(margin, paperW-margin, p.y+6, 0.75)
			p.y += 12
		case "facts":
			for i := 0; i+1 < len(args); i += 2 {
				lines := plain.wrap(10, inner-150, args[i+1])
				p.room(float64(len(lines)) * 15)
				p.text(plain, 10, margin, p.y, 0.35, args[i])
				for _, l := range lines {
					p.room(15)
					p.text(plain, 10, margin+150, p.y, 0, l)
					p.y += 15
				}
			}
			p.y += 4
		case "sums":
			p.y += 6
			for i := 0; i+1 < len(args); i += 2 {
				f, size := plain, 10.0
				if i+3 >= len(args) {
					f, size = strong, 13
				}
				p.room(20)
				right := paperW - margin
				p.text(f, size, right-210, p.y, 0, args[i])
				p.text(f, size, right-f.width(size, args[i+1]), p.y, 0, args[i+1])
				p.y += size * 1.6
			}
			p.y += 4
		case "columns":
			cols = nil
			all := 0
			for i := 0; i+2 < len(args); i += 3 {
				n, _ := strconv.Atoi(args[i])
				all += max(n, 1)
			}
			x := margin
			for i := 0; i+2 < len(args); i += 3 {
				n, _ := strconv.Atoi(args[i])
				w := inner * float64(max(n, 1)) / float64(all)
				cols = append(cols, column{x, w, args[i+1] == "r", args[i+2]})
				x += w
			}
			p.room(60)
			p.table(cols)
		case "row":
			if cols != nil {
				p.heads = func() { p.table(cols) }
				p.row(plain, 9, 0, cols, args)
				p.line(margin, paperW-margin, p.y, 0.85)
			}
		}
	}
	return p.file(ansi(title))
}

func (p *paper) table(cols []column) {
	heads := p.heads
	p.heads = nil
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.head
	}
	p.row(strong, 9, 0.2, cols, names)
	p.line(margin, paperW-margin, p.y, 0.4)
	p.heads = heads
}

// file is the document itself: its objects, and where each is.
func (p *paper) file(title string) []byte {
	var b bytes.Buffer
	var at []int
	object := func(format string, args ...any) {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n", len(at))
		fmt.Fprintf(&b, format, args...)
		b.WriteString("\nendobj\n")
	}
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	kids := make([]string, len(p.pages))
	for i := range p.pages {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	object("<< /Type /Catalog /Pages 2 0 R >>")
	object("<< /Type /Pages /Count %d /Kids [%s] >>", len(kids), strings.Join(kids, " "))
	for _, name := range []string{"Helvetica", "Helvetica-Bold"} {
		object("<< /Type /Font /Subtype /Type1 /BaseFont /%s /Encoding /WinAnsiEncoding >>", name)
	}
	object("<< /Title (%s) >>", escaped(title))
	for i, page := range p.pages {
		foot := fmt.Sprintf("%s    %d / %d", title, i+1, len(p.pages))
		fmt.Fprintf(page, "BT 0.45 g /F1 8.0 Tf %.2f 34 Td (%s) Tj ET\n", paperW-margin-plain.width(8, foot), escaped(foot))
		object("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>", paperW, paperH, 7+2*i)
		var small bytes.Buffer
		w := zlib.NewWriter(&small)
		w.Write(page.Bytes())
		w.Close()
		object("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", small.Len(), small.Bytes())
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, n := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(at)+1, xref)
	return b.Bytes()
}

// Those that Windows put where Latin-1 has none, from 0x80.
var others = []rune("€\x00‚ƒ„…†‡ˆ‰Š‹Œ\x00Ž\x00\x00‘’“”•–—˜™š›œ\x00žŸ")

// ansi is a text as the fonts have it, a byte for each letter. One that they do not
// have is a question mark.
func ansi(s string) string {
	b := make([]byte, 0, len(s))
next:
	for _, r := range s {
		switch {
		case r == '\n' || r >= 32 && r < 127 || r >= 161 && r <= 255:
			b = append(b, byte(r))
		case r == '\t' || r == 0xa0 || r == 0x202f:
			b = append(b, ' ')
		case r == '−':
			b = append(b, '-')
		case r < 32 || r == 127:
		default:
			for i, o := range others {
				if o == r {
					b = append(b, byte(0x80+i))
					continue next
				}
			}
			b = append(b, '?')
		}
	}
	return string(b)
}

var escapes = strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)", "\n", " ")

func escaped(s string) string { return escapes.Replace(s) }

// How wide each letter is, from the space on, in thousandths of the size: Helvetica.
var regular = [224]int{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584, 750,
	556, 0, 222, 556, 333, 1000, 556, 556, 333, 1000, 667, 333, 1000, 0, 611, 0,
	0, 222, 222, 333, 333, 350, 556, 1000, 333, 1000, 500, 333, 944, 0, 500, 667,
	278, 333, 556, 556, 556, 556, 260, 556, 333, 737, 370, 556, 584, 333, 737, 552,
	400, 549, 333, 333, 333, 576, 537, 333, 333, 333, 365, 556, 834, 834, 834, 611,
	667, 667, 667, 667, 667, 667, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
	722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611,
	556, 556, 556, 556, 556, 556, 889, 500, 556, 556, 556, 556, 278, 278, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 549, 611, 556, 556, 556, 556, 500, 556, 500,
}

// How wide each letter is, from the space on, in thousandths of the size: Helvetica-Bold.
var bold = [224]int{
	278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584, 750,
	556, 0, 278, 556, 500, 1000, 556, 556, 333, 1000, 667, 333, 1000, 0, 611, 0,
	0, 278, 278, 500, 500, 350, 556, 1000, 333, 1000, 556, 333, 944, 0, 500, 667,
	278, 333, 556, 556, 556, 556, 280, 556, 333, 737, 370, 556, 584, 333, 737, 552,
	400, 549, 333, 333, 333, 576, 556, 333, 333, 333, 365, 556, 834, 834, 834, 611,
	722, 722, 722, 722, 722, 722, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
	722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611,
	556, 556, 556, 556, 556, 556, 889, 556, 556, 556, 556, 556, 278, 278, 278, 278,
	611, 611, 611, 611, 611, 611, 611, 549, 611, 611, 611, 611, 611, 556, 611, 556,
}
