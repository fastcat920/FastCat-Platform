package control

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"golang.org/x/net/idna"
	"html"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

var errMailUnconfirmed = errors.New("smtp acknowledgement missing")

var mailColors = map[string]string{"default": "#2850ce", "classic": "#334155", "ez": "#077b72", "fastcat": "#193aaa"}

func (c mailConfig) valid() bool {
	host, e := idna.Lookup.ToASCII(c.Host)
	return e == nil && host == c.Host && len(host) > 0 && len(host) <= 253 && !strings.ContainsAny(host, " :/\\[]@") && c.Port > 0 && c.Port <= 65535 && (c.Encryption == "ssl" || c.Encryption == "tls") && c.Username != "" && len(c.Username) <= 254 && c.Name != "" && len(c.Name) <= 100 && !strings.ContainsAny(c.Username+c.Name+c.From, "\x00\r\n") && email(c.From) != "" && mailColors[c.Template] != ""
}
func (c mailConfig) render(key string, msg any) (string, []byte, error) {
	var to, subject, text string
	switch v := msg.(type) {
	case VerificationMessage:
		to = v.Recipient
		subject = map[string]string{"register": "注册验证码", "reset": "重置密码验证码", "email": "修改邮箱验证码"}[v.Purpose]
		if subject == "" {
			return "", nil, bad
		}
		text = "您的验证码为 " + v.Code + "，请在有效期内使用。\n请勿将验证码提供给他人。若非本人操作，请忽略此邮件。"
	case map[string]string:
		to = v["recipient"]
		subject = v["subject"]
		text = v["text"]
	default:
		return "", nil, bad
	}
	if !c.valid() || email(to) == "" || subject == "" || text == "" || strings.ContainsAny(subject+to, "\r\n\x00") {
		return "", nil, bad
	}
	title := html.EscapeString(subject)
	body := strings.ReplaceAll(html.EscapeString(text), "\n", "<br>")
	name := html.EscapeString(c.Name)
	color := mailColors[c.Template]
	switch c.Template {
	case "ez":
		body = "<h3>" + title + "</h3>" + body + "<p>" + name + "</p>"
	case "classic":
		body = "<strong>" + name + "</strong><hr><h2>" + title + "</h2>" + body
	case "fastcat":
		body = "<div style='background:#193aaa;color:white;padding:20px;font-size:24px'>" + name + "</div><div style='padding:20px'><h2>" + title + "</h2>" + body + "</div>"
	default:
		body = "<h2 style='color:" + color + "'>" + name + "</h2><h3>" + title + "</h3>" + body
	}
	body = "<html><body><div style='max-width:580px;margin:auto;padding:24px;line-height:1.7;font-family:sans-serif;color:#172338;border-top:4px solid " + color + "'>" + body + "</div></body></html>"
	from := mail.Address{Name: c.Name, Address: c.From}
	_, domain, _ := strings.Cut(c.From, "@")
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: <%s>\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%x@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", from.String(), to, mime.BEncoding.Encode("UTF-8", "【"+c.Name+"】"+subject), time.Now().Format(time.RFC1123Z), sha256.Sum256([]byte(key)), domain)
	data := base64.StdEncoding.EncodeToString([]byte(body))
	for len(data) > 0 {
		n := min(76, len(data))
		b.WriteString(data[:n] + "\r\n")
		data = data[n:]
	}
	return to, []byte(b.String()), nil
}

type smtpLogin struct {
	user, password string
	step           int
}

func (a *smtpLogin) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, bad
	}
	return "LOGIN", nil, nil
}
func (a *smtpLogin) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.step++
	switch a.step {
	case 1:
		return []byte(a.user), nil
	case 2:
		return []byte(a.password), nil
	}
	return nil, bad
}
func (s *Server) smtpSend(ctx context.Context, c mailConfig, sealed []byte, key string, msg any) error {
	to, body, e := c.render(key, msg)
	if e != nil {
		return e
	}
	pass, e := s.credentialCipher("FastCat SMTP v1").Open(nil, nil, sealed, nil)
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	addrs, e := net.DefaultResolver.LookupNetIP(ctx, "ip", c.Host)
	if e != nil {
		return e
	}
	for _, addr := range addrs {
		if !publicRouteIP(addr.Unmap()) {
			continue
		}
		conn, e := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(addr.String(), strconv.Itoa(c.Port)))
		if e != nil {
			continue
		}
		defer conn.Close()
		until, _ := ctx.Deadline()
		conn.SetDeadline(until)
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		return c.transmit(conn, &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}, string(pass), to, body)
	}
	return bad
}
func (c mailConfig) transmit(conn net.Conn, config *tls.Config, password, to string, body []byte) error {
	if c.Encryption == "ssl" {
		conn = tls.Client(conn, config)
	}
	client, e := smtp.NewClient(conn, c.Host)
	if e != nil {
		return e
	}
	defer client.Close()
	if c.Encryption == "tls" {
		if e = client.StartTLS(config); e != nil {
			return e
		}
	}
	ok, methods := client.Extension("AUTH")
	if !ok {
		return bad
	}
	var auth smtp.Auth = smtp.PlainAuth("", c.Username, password, c.Host)
	if !strings.Contains(methods, "PLAIN") && strings.Contains(methods, "LOGIN") {
		auth = &smtpLogin{user: c.Username, password: password}
	}
	if e = client.Auth(auth); e != nil {
		return e
	}
	if e = client.Mail(c.From); e != nil {
		return e
	}
	if e = client.Rcpt(to); e != nil {
		return e
	}
	w, e := client.Data()
	if e != nil {
		return e
	}
	if _, e = w.Write(body); e != nil {
		return e
	}
	if e = w.Close(); e != nil {
		// DATA may already have been accepted when the final reply is lost.
		var rejection *textproto.Error
		if !errors.As(e, &rejection) {
			return errMailUnconfirmed
		}
		return e
	}
	_ = client.Quit()
	return nil
}
