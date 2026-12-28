package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The pages of a document, as they were before they were compressed.
func pages(t *testing.T, doc []byte) []string {
	t.Helper()
	var out []string
	for _, part := range bytes.Split(doc, []byte("\nstream\n"))[1:] {
		r, err := zlib.NewReader(bytes.NewReader(part))
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

func TestEachObjectIsWhereItIsSaid(t *testing.T) {
	doc := Write("Orden (1)", [][]string{{"title", "Año nuevo"}, {"text", "a"}})
	table := doc[bytes.LastIndex(doc, []byte("\nxref\n")):]
	for i, m := range regexp.MustCompile(`(\d{10}) 00000 n `).FindAllSubmatch(table, -1) {
		at, _ := strconv.Atoi(string(m[1]))
		if want := fmt.Sprintf("%d 0 obj", i+1); !bytes.HasPrefix(doc[at:], []byte(want)) {
			t.Errorf("object %d is not at %d", i+1, at)
		}
	}
	if !strings.Contains(pages(t, doc)[0], "(A\xf1o nuevo)") {
		t.Error("the accents are not as the font has them")
	}
}

func TestALongTableHasItsHeadingInEachPage(t *testing.T) {
	parts := [][]string{{"columns", "3", "l", "Producto", "1", "r", "Monto"}}
	for i := range 100 {
		parts = append(parts, []string{"row", fmt.Sprintf("Producto %d", i), "$ 1.000"})
	}
	all := pages(t, Write("x", append(parts, []string{"text", "Fin"})))
	if len(all) < 2 {
		t.Fatalf("there are %d pages", len(all))
	}
	rows := 0
	for i, p := range all {
		if strings.Count(p, "(Producto) Tj") != 1 {
			t.Errorf("the page %d has not one heading", i+1)
		}
		if !strings.Contains(p, fmt.Sprintf("%d / %d", i+1, len(all))) {
			t.Errorf("the page %d has not its number", i+1)
		}
		rows += strings.Count(p, "(Producto ")
	}
	if rows != 100 {
		t.Errorf("there are %d rows", rows)
	}
}

func TestWhatDoesNotFitIsInMoreLines(t *testing.T) {
	for _, s := range []string{strings.Repeat("palabra ", 60), strings.Repeat("x", 400)} {
		for _, l := range plain.wrap(10, 200, s) {
			if plain.width(10, l) > 200 {
				t.Errorf("%q is too wide", l)
			}
		}
		if got := strings.Join(plain.wrap(10, 200, s), ""); strings.ReplaceAll(got, " ", "") != strings.ReplaceAll(s, " ", "") {
			t.Error("something was lost")
		}
	}
	Write("", [][]string{{"columns", "1", "l", ""}, {"row", strings.Repeat("a\n", 500)}, {"row"}, {"columns"}, {"row", "a"}, {}, {"facts", "a"}})
}
