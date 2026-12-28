package safe

import (
	"bytes"
	"errors"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

// SendMail gives a mail to the server of a URL: smtp://user:password@host:587.
// from is an address, or a name and an address: Café Aurora <hola@example.com>.
// What it says goes twice, as text and as HTML, and whoever reads it sees the one
// that their program shows. With no html it is only text.
func SendMail(server, from, to, subject, text, html string) error {
	u, err := url.Parse(server)
	if err != nil {
		return err
	}
	sender, err := mail.ParseAddress(from)
	if err != nil {
		return errors.New("who sends it: " + err.Error())
	}
	receiver, err := mail.ParseAddress(to)
	if err != nil {
		return errors.New("who receives it: " + err.Error())
	}
	written, err := message(sender, receiver, subject, text, html, time.Now(), Token(letters, 24))
	if err != nil {
		return err
	}
	var auth smtp.Auth
	if u.User != nil {
		password, _ := u.User.Password()
		auth = smtp.PlainAuth("", u.User.Username(), password, u.Hostname())
	}
	return smtp.SendMail(u.Host, auth, sender.Address, []string{receiver.Address}, written)
}

const letters = "abcdefghijklmnopqrstuvwxyz0123456789"

// message writes it whole, in short lines, and all of them ASCII, as every server takes. The
// mark tells it from every other, and parts it in two.
func message(from, to *mail.Address, subject, text, html string, now time.Time, mark string) ([]byte, error) {
	if strings.ContainsAny(subject, "\r\n") {
		return nil, errors.New("a line's end in a subject")
	}
	var b bytes.Buffer
	header := func(name, value string) { b.WriteString(name + ": " + value + "\r\n") }
	part := func(kind, body string) {
		header("Content-Type", kind+"; charset=utf-8")
		header("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		w := quotedprintable.NewWriter(&b)
		w.Write([]byte(body))
		w.Close()
		b.WriteString("\r\n")
	}
	header("From", folded(from.String()))
	header("To", folded(to.String()))
	header("Subject", folded(mime.QEncoding.Encode("utf-8", subject)))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", "<"+mark+from.Address[strings.LastIndex(from.Address, "@"):]+">")
	header("MIME-Version", "1.0")
	if html == "" {
		part("text/plain", text)
		return b.Bytes(), nil
	}
	// the last is the one that is preferred
	header("Content-Type", "multipart/alternative; boundary=\""+mark+"\"")
	b.WriteString("\r\n--" + mark + "\r\n")
	part("text/plain", text)
	b.WriteString("--" + mark + "\r\n")
	part("text/html", html)
	b.WriteString("--" + mark + "--\r\n")
	return b.Bytes(), nil
}

// folded puts each encoded word of a long header in a line of its own.
func folded(value string) string {
	return strings.ReplaceAll(value, "?= =?", "?=\r\n =?")
}
