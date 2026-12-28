package safe

import (
	"bufio"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"
)

const (
	long = "Tu liquidación de septiembre está lista: hacé tu factura por el neto, $ 1.234.567,50, a nombre de la compañía de tu país — y subila"
	text = "Hola, Ñandú:\n\nLa línea que sigue es larga.\n" + long + " " + long + " " + long + "\n.\n.. y dos puntos\nfin = 1"
	html = "<!doctype html><p style=\"color:#123\">" + long + long + "</p>"
)

// What a mail says, as a program that reads mails has it.
func read(t *testing.T, raw []byte) (subject, from, to string, parts map[string]string) {
	t.Helper()
	for i, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 90 || strings.ContainsAny(line, "\r\n") {
			t.Errorf("line %d has %d characters, or a line's end alone: %q", i, len(line), line)
		}
		for _, c := range line {
			if c > 126 {
				t.Errorf("line %d is not ASCII: %q", i, line)
			}
		}
	}
	m, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	subject, err = new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Header.Date(); err != nil {
		t.Error(err)
	}
	address := func(name string) string {
		a, err := m.Header.AddressList(name)
		if err != nil || len(a) != 1 {
			t.Fatalf("%s: %v %v", name, a, err)
		}
		return a[0].Name + "|" + a[0].Address
	}
	kind, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	parts = map[string]string{}
	if kind != "multipart/alternative" {
		b, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
		parts[kind] = string(b)
	} else {
		for r := multipart.NewReader(m.Body, params["boundary"]); ; {
			p, err := r.NextPart() // which decodes it
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			parts[strings.Split(p.Header.Get("Content-Type"), ";")[0]] = string(b)
		}
	}
	return subject, address("From"), address("To"), parts
}

func plain(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

func TestMessage(t *testing.T) {
	from, to := &mail.Address{Name: "Café \"Ñ\"", Address: "hola@example.com"}, &mail.Address{Name: strings.Repeat("José Muñoz ", 9) + "Sosa", Address: "jose@example.com"}
	for _, page := range []string{"", html} {
		raw, err := message(from, to, long, text, page, time.Now(), "mark")
		if err != nil {
			t.Fatal(err)
		}
		subject, f, r, parts := read(t, raw)
		if subject != long || f != from.Name+"|"+from.Address || r != to.Name+"|"+to.Address {
			t.Errorf("%q, from %q, to %q", subject, f, r)
		}
		if plain(parts["text/plain"]) != text || plain(parts["text/html"]) != page {
			t.Errorf("it says %q", parts)
		}
	}
	if _, err := message(from, to, "one\nBcc: other@example.com", text, "", time.Now(), "mark"); err == nil {
		t.Error("a subject may write a header")
	}
}

// A server of mails that takes one.
func TestSendMail(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	envelope, got := make(chan string, 9), make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { io.WriteString(c, s+"\r\n") }
		say("220 here")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			switch strings.ToUpper(line[:4]) {
			case "MAIL", "RCPT":
				envelope <- strings.TrimSpace(line)
				say("250 ok")
			case "DATA":
				say("354 go on")
				var b strings.Builder
				for {
					line, _ := r.ReadString('\n')
					if line == ".\r\n" {
						break
					}
					b.WriteString(strings.TrimPrefix(line, "."))
				}
				got <- b.String()
				say("250 ok")
			case "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	if err := SendMail("smtp://"+l.Addr().String(), "Café <hola@example.com>", "ana@example.com", "¡Hola!", text, html); err != nil {
		t.Fatal(err)
	}
	if a, b := <-envelope, <-envelope; !strings.HasPrefix(a, "MAIL FROM:<hola@example.com>") || b != "RCPT TO:<ana@example.com>" {
		t.Errorf("%q %q", a, b)
	}
	subject, _, _, parts := read(t, []byte(<-got))
	if subject != "¡Hola!" || plain(parts["text/plain"]) != text || plain(parts["text/html"]) != html {
		t.Errorf("%q %q", subject, parts)
	}
	if err := SendMail("smtp://"+l.Addr().String(), "hola@example.com", "a@example.com\r\nRCPT TO:<b@example.com>", "x", "y", ""); err == nil {
		t.Error("an address may write a command")
	}
}
