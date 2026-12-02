package notify

import (
	"net/smtp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSMTPAuthPicksMechanism(t *testing.T) {
	cases := []struct {
		name  string
		offer []string
		want  string
	}{
		{"plain preferred", []string{"LOGIN", "PLAIN"}, "PLAIN"},
		{"office365 offers only login", []string{"LOGIN", "XOAUTH2"}, "LOGIN"},
		{"case does not matter", []string{"login"}, "LOGIN"},
		{"nothing advertised falls back to plain", nil, "PLAIN"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := newSMTPAuth("smtp.example.com", "me@example.com", "pw")
			proto, _, err := a.Start(&smtp.ServerInfo{Name: "smtp.example.com", TLS: true, Auth: c.offer})
			require.NoError(t, err)
			require.Equal(t, c.want, proto)
		})
	}
}

func TestLoginAuthAnswersChallenges(t *testing.T) {
	a := &loginAuth{username: "me@example.com", password: "s3cret"}
	_, ir, err := a.Start(&smtp.ServerInfo{Name: "smtp.example.com", TLS: true})
	require.NoError(t, err)
	require.Nil(t, ir)

	u, err := a.Next([]byte("Username:"), true)
	require.NoError(t, err)
	require.Equal(t, "me@example.com", string(u))
	p, err := a.Next([]byte("Password:"), true)
	require.NoError(t, err)
	require.Equal(t, "s3cret", string(p))

	_, err = a.Next([]byte("something else"), true)
	require.Error(t, err)
}

func TestLoginAuthRefusesPlaintextRemote(t *testing.T) {
	a := &loginAuth{username: "u", password: "p"}
	_, _, err := a.Start(&smtp.ServerInfo{Name: "smtp.example.com", TLS: false})
	require.Error(t, err)
	_, _, err = a.Start(&smtp.ServerInfo{Name: "localhost", TLS: false})
	require.NoError(t, err)
}
