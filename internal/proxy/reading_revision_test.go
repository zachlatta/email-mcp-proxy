package proxy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestM3HTMLLinkTargets(t *testing.T) {
	for _, raw := range []string{
		"Content-Type: text/html; charset=utf-8\r\n\r\n<p>Visit <a href=\"https://example.com/path?q=1&amp;b=2\">our site</a></p>",
		"Content-Type: multipart/alternative; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nVisit our site\r\n--x\r\nContent-Type: text/html\r\n\r\n<a href=\"https://example.com/path?q=1&amp;b=2\">our site</a>\r\n--x--\r\n",
	} {
		v, e := parseMessage([]byte(raw), MailArgs{}, false)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(v)
		if !strings.Contains(string(b), "https://example.com/path?q=1") {
			t.Fatalf("lost href: %s", b)
		}
	}
}

func TestM4LegacyCharsets(t *testing.T) {
	cases := []struct{ name, raw, want, subject string }{
		{"top-level latin1", "Subject: =?ISO-8859-1?Q?caf=E9?=\r\nFrom: =?ISO-8859-1?Q?Andr=E9?= <a@example.com>\r\nContent-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\ncaf=E9", "café", "café"},
		{"multipart windows1252", "Subject: =?windows-1252?Q?=80_offer?=\r\nContent-Type: multipart/alternative; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain; charset=windows-1252\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nPrice =80\r\n--x--\r\n", "Price €", "€ offer"},
		{"shiftjis", "Subject: =?Shift_JIS?B?k/qWew==?=\r\nContent-Type: text/plain; charset=Shift_JIS\r\nContent-Transfer-Encoding: base64\r\n\r\nk/qWew==", "日本", "日本"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, e := parseMessage([]byte(tc.raw), MailArgs{}, false)
			if e != nil {
				t.Fatal(e)
			}
			m := v.(Message)
			if !strings.Contains(m.Body, tc.want) || m.Subject != tc.subject {
				t.Fatalf("got body=%q subject=%q", m.Body, m.Subject)
			}
		})
	}
}
