// Package sheet reads the files that people make with a spreadsheet, and writes books
// of Excel: what a Lif program is given and gives is rows of cells.
package sheet

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"io"
	"math/big"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// What Lif.Sheet knows by these words.
var (
	errOld    = errors.New("old")    // a book of the Excel of before 2007
	errBroken = errors.New("broken") // not a sheet, or not whole
	errLarge  = errors.New("large")
)

// The most that a part of a book may be once it is not compressed any more: a small file
// can be made to grow without end.
const most = 200 << 20

const lastRow = 1 << 20 // of Excel

// Read is the rows of a text with separators, or of the first sheet of a book. The row n
// of the file is the element n-1, so those that are empty are there too.
func Read(data []byte) ([][]string, error) {
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return readBook(data)
	case bytes.HasPrefix(data, []byte("\xd0\xcf\x11\xe0")):
		return nil, errOld
	}
	t := text(data)
	if strings.ContainsRune(t, 0) {
		return nil, errBroken
	}
	return readText(t)
}

// text is what the bytes say. Excel writes its CSV as UTF-8, with a mark or without it, as
// Windows-1252 or as UTF-16, and says which only by the mark.
func text(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\xef\xbb\xbf")):
		return string(b[3:])
	case bytes.HasPrefix(b, []byte("\xff\xfe")), bytes.HasPrefix(b, []byte("\xfe\xff")):
		low := 0
		if b[0] == 0xfe {
			low = 1
		}
		units := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			units = append(units, uint16(b[i+low])|uint16(b[i+1-low])<<8)
		}
		return string(utf16.Decode(units))
	case utf8.Valid(b):
		return string(b)
	}
	var s strings.Builder
	for _, c := range b {
		if c >= 0x80 && c < 0xa0 {
			s.WriteRune(windows[c-0x80])
		} else {
			s.WriteRune(rune(c))
		}
	}
	return s.String()
}

var windows = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

func readText(t string) ([][]string, error) {
	r := csv.NewReader(strings.NewReader(t))
	r.Comma = separator(t)
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	var rows [][]string
	line, seen := 1, int64(0) // the line that comes next, and what was gone through
	for {
		fields, err := r.Read()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, errBroken
		}
		// the reader says nothing of the lines that are empty
		first, _ := r.FieldPos(0)
		rows = append(rows, make([][]string, first-line)...)
		rows = append(rows, fields)
		if len(rows) > lastRow {
			return nil, errLarge
		}
		line += strings.Count(t[seen:r.InputOffset()], "\n")
		seen = r.InputOffset()
	}
}

// separator is the one there is most of in the first line that says something. In much of
// the world it is the semicolon, since the comma is in the numbers.
func separator(t string) rune {
	for line := range strings.Lines(t) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		count, quoted := map[rune]int{}, false
		for _, c := range line {
			if c == '"' {
				quoted = !quoted
			} else if !quoted {
				count[c]++
			}
		}
		best := ','
		for _, c := range ";\t" {
			if count[c] > count[best] {
				best = c
			}
		}
		return best
	}
	return ','
}

// Books ---------------------------------------------------------------

func readBook(data []byte) ([][]string, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errBroken
	}
	var book struct {
		Sheets []struct {
			State string `xml:"state,attr"`
			ID    string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
			Loose string `xml:"http://purl.oclc.org/ooxml/officeDocument/relationships id,attr"` // of the strict kind
		} `xml:"sheets>sheet"`
	}
	if err := part(z, "xl/workbook.xml", func(r io.Reader) error { return xml.NewDecoder(r).Decode(&book) }); err != nil {
		return nil, err
	}
	var links struct {
		All []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := part(z, "xl/_rels/workbook.xml.rels", func(r io.Reader) error { return xml.NewDecoder(r).Decode(&links) }); err != nil {
		return nil, err
	}
	name := ""
	for _, s := range book.Sheets {
		if s.State == "hidden" || s.State == "veryHidden" {
			continue
		}
		for _, l := range links.All {
			if l.ID != "" && (l.ID == s.ID || l.ID == s.Loose) {
				name = l.Target
			}
		}
		break
	}
	if name == "" {
		return nil, errBroken
	}
	if strings.HasPrefix(name, "/") {
		name = name[1:]
	} else {
		name = path.Join("xl", name)
	}
	var shared []string
	if err := part(z, "xl/sharedStrings.xml", func(r io.Reader) (err error) { shared, err = readShared(r); return }); err != nil && err != errNone {
		return nil, err
	}
	var rows [][]string
	if err := part(z, name, func(r io.Reader) (err error) { rows, err = readRows(r, shared); return }); err != nil {
		if err == errNone {
			err = errBroken
		}
		return nil, err
	}
	return rows, nil
}

var errNone = errors.New("there is no such part")

func part(z *zip.Reader, name string, go_ func(io.Reader) error) error {
	for _, f := range z.File {
		if !strings.EqualFold(f.Name, name) {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return errBroken
		}
		defer r.Close()
		limited := &io.LimitedReader{R: r, N: most}
		err = go_(limited)
		if limited.N <= 0 || err == errLarge {
			return errLarge
		}
		if err != nil {
			return errBroken
		}
		return nil
	}
	return errNone
}

// readShared is the texts of a book, which its cells say by their number.
func readShared(r io.Reader) ([]string, error) {
	d := xml.NewDecoder(r)
	var all []string
	for {
		t, err := d.Token()
		if err == io.EOF {
			return all, nil
		}
		if err != nil {
			return nil, err
		}
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "si" {
			s, err := texts(d)
			if err != nil {
				return nil, err
			}
			all = append(all, s)
		}
	}
}

// texts is all that the t of an element say, up to its end, but for how it is read aloud.
func texts(d *xml.Decoder) (string, error) {
	var s strings.Builder
	depth, inT := 1, 0
	for depth > 0 {
		t, err := d.Token()
		if err != nil {
			return "", err
		}
		switch e := t.(type) {
		case xml.StartElement:
			if e.Name.Local == "rPh" {
				if err := d.Skip(); err != nil {
					return "", err
				}
				continue
			}
			depth++
			if e.Name.Local == "t" {
				inT = depth
			}
		case xml.EndElement:
			if inT == depth {
				inT = 0
			}
			depth--
		case xml.CharData:
			if inT > 0 {
				s.Write(e)
			}
		}
	}
	return s.String(), nil
}

func readRows(r io.Reader, shared []string) ([][]string, error) {
	d := xml.NewDecoder(r)
	var rows [][]string
	var kind, value string
	column := 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		switch e := t.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "row":
				n := len(rows) + 1
				if at, err := strconv.Atoi(attribute(e, "r")); err == nil {
					n = at
				}
				if n <= len(rows) || n > lastRow {
					return nil, errBroken
				}
				for len(rows) < n {
					rows = append(rows, nil)
				}
				column = 0
			case "c":
				if len(rows) == 0 {
					return nil, errBroken
				}
				kind, value = attribute(e, "t"), ""
				if at := columnOf(attribute(e, "r")); at > 0 {
					column = at
				} else {
					column++
				}
				if column > 16384 {
					return nil, errBroken
				}
			case "is":
				if value, err = texts(d); err != nil {
					return nil, err
				}
			case "v":
				if err := d.DecodeElement(&value, &e); err != nil {
					return nil, err
				}
			}
		case xml.EndElement:
			if e.Name.Local != "c" {
				continue
			}
			switch kind {
			case "s":
				i, err := strconv.Atoi(strings.TrimSpace(value))
				if err != nil || i < 0 || i >= len(shared) {
					return nil, errBroken
				}
				value = shared[i]
			case "", "n":
				value = number(value)
			}
			if value == "" {
				continue
			}
			row := rows[len(rows)-1]
			for len(row) < column {
				row = append(row, "")
			}
			row[column-1] = value
			rows[len(rows)-1] = row
		}
	}
}

func attribute(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// columnOf is 28 for AB7, and 0 for what is no place.
func columnOf(place string) int {
	n := 0
	for _, c := range place {
		if c < 'A' || c > 'Z' {
			break
		}
		n = n*26 + int(c-'A') + 1
		if n > 16384 {
			return n
		}
	}
	return n
}

// number is one as it is seen and not as it is kept, which may be 1.2345678E+12.
func number(v string) string {
	v = strings.TrimSpace(v)
	if !strings.ContainsAny(v, "eE.") || len(v) > 40 {
		return v
	}
	f, ok := new(big.Float).SetPrec(120).SetString(v)
	if !ok || f.MantExp(nil) > 400 || f.MantExp(nil) < -400 {
		return v
	}
	s := f.Text('f', 15)
	return strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
}

// Write is a book with one sheet, whose first row is its heading. Each cell begins with
// what it is: t a text, n a number, d a day or a day and an hour, as 2026-12-28 14:05.
func Write(title string, rows [][]string) []byte {
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	put := func(name, body string) {
		w, _ := z.Create(name)
		io.WriteString(w, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\n"+body)
	}
	const main, office = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`, "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	put("[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`)
	put("_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="`+office+`/officeDocument" Target="xl/workbook.xml"/></Relationships>`)
	put("xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="`+office+`/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="`+office+`/styles" Target="styles.xml"/></Relationships>`)
	put("xl/workbook.xml", `<workbook `+main+` xmlns:r="`+office+`"><sheets><sheet name="`+escaped(titled(title))+`" sheetId="1" r:id="rId1"/></sheets></workbook>`)
	// the styles are those that cell says by their number
	put("xl/styles.xml", `<styleSheet `+main+`><numFmts count="2"><numFmt numFmtId="164" formatCode="dd/mm/yyyy"/><numFmt numFmtId="165" formatCode="dd/mm/yyyy\ hh:mm"/></numFmts><fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf/></cellStyleXfs><cellXfs count="5"><xf/><xf fontId="1" applyFont="1"/><xf numFmtId="4" applyNumberFormat="1"/><xf numFmtId="164" applyNumberFormat="1"/><xf numFmtId="165" applyNumberFormat="1"/></cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`)

	var s strings.Builder
	s.WriteString(`<worksheet ` + main + `><sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews><cols>`)
	for i, w := range widths(rows) {
		n := strconv.Itoa(i + 1)
		s.WriteString(`<col min="` + n + `" max="` + n + `" width="` + strconv.Itoa(w) + `" customWidth="1"/>`)
	}
	s.WriteString(`</cols><sheetData>`)
	for i, row := range rows {
		s.WriteString(`<row r="` + strconv.Itoa(i+1) + `">`)
		for _, c := range row {
			cell(&s, c, i == 0)
		}
		s.WriteString(`</row>`)
	}
	s.WriteString(`</sheetData></worksheet>`)
	body := s.String()
	if len(rows) == 0 || len(rows[0]) == 0 {
		body = strings.Replace(body, `<cols></cols>`, "", 1)
	}
	put("xl/worksheets/sheet1.xml", body)
	z.Close()
	return out.Bytes()
}

func cell(s *strings.Builder, c string, heading bool) {
	if len(c) < 2 {
		s.WriteString(`<c/>`)
		return
	}
	kind, v := c[0], c[1:]
	if kind == 'n' {
		if _, err := strconv.ParseFloat(v, 64); err == nil {
			style := ""
			if strings.Contains(v, ".") {
				style = ` s="2"`
			}
			s.WriteString(`<c` + style + `><v>` + v + `</v></c>`)
			return
		}
	}
	if kind == 'd' {
		if n, whole, ok := serial(v); ok {
			style := "4"
			if whole {
				style = "3"
			}
			s.WriteString(`<c s="` + style + `"><v>` + n + `</v></c>`)
			return
		}
	}
	style := ""
	if heading {
		style = ` s="1"`
	}
	s.WriteString(`<c` + style + ` t="inlineStr"><is><t xml:space="preserve">` + escaped(v) + `</t></is></c>`)
}

// serial is a moment as Excel counts it: days since the end of 1899, and whether it has no hour.
func serial(v string) (string, bool, bool) {
	day, err := time.Parse("2006-01-02", v)
	whole := err == nil
	if !whole {
		if day, err = time.Parse("2006-01-02 15:04", v); err != nil {
			return "", false, false
		}
	}
	since := day.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC))
	return strconv.FormatFloat(since.Hours()/24, 'f', -1, 64), whole, true
}

func widths(rows [][]string) []int {
	if len(rows) == 0 {
		return nil
	}
	ws := make([]int, len(rows[0]))
	for _, row := range rows[:min(len(rows), 500)] {
		for i, c := range row {
			if i < len(ws) {
				ws[i] = max(ws[i], min(utf8.RuneCountInString(c)+2, 60), 8)
			}
		}
	}
	return ws
}

func escaped(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// titled is a name that Excel takes for a sheet.
func titled(t string) string {
	t = strings.Map(func(c rune) rune {
		if strings.ContainsRune(`[]:*?/\'`, c) {
			return ' '
		}
		return c
	}, t)
	if r := []rune(t); len(r) > 31 {
		t = string(r[:31])
	}
	if strings.TrimSpace(t) == "" {
		return "1"
	}
	return t
}
