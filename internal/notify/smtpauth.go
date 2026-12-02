package notify

import (
	"errors"
	"net/smtp"
	"slices"
	"strings"
)

// smtpAuth logs in with whichever mechanism the server offers: PLAIN when it
// is advertised, otherwise LOGIN. Microsoft 365 / Outlook (smtp.office365.com)
// advertises only LOGIN and XOAUTH2, and answers PLAIN with
// "504 5.7.4 Unrecognized authentication type".
type smtpAuth struct {
	host, username, password string
	inner                    smtp.Auth
}

func newSMTPAuth(host, username, password string) *smtpAuth {
	return &smtpAuth{host: host, username: username, password: password}
}

// Start picks the mechanism from the server's advertised list.
func (a *smtpAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	has := func(m string) bool {
		return slices.ContainsFunc(server.Auth, func(s string) bool { return strings.EqualFold(s, m) })
	}
	if !has("PLAIN") && has("LOGIN") {
		a.inner = &loginAuth{username: a.username, password: a.password}
	} else {
		a.inner = smtp.PlainAuth("", a.username, a.password, a.host)
	}
	return a.inner.Start(server)
}

func (a *smtpAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	return a.inner.Next(fromServer, more)
}

// loginAuth implements AUTH LOGIN, which net/smtp does not provide. Like
// smtp.PlainAuth it refuses to send the password over an unencrypted
// connection to anything but localhost.
type loginAuth struct{ username, password string }

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && server.Name != "localhost" && server.Name != "127.0.0.1" && server.Name != "::1" {
		return "", nil, errors.New("refusing to send a password over an unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(fromServer))) {
	case "username:":
		return []byte(a.username), nil
	case "password:":
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected server challenge during LOGIN")
}
