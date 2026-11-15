package proxy

import "testing"

func TestEnvelopeRequiresBothKeysAndAccount(t *testing.T) {
	server, client := random(), random()
	blob, err := seal(server, client, "account-a", []byte("app-secret"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		s, c, a string
		ok      bool
	}{{server, client, "account-a", true}, {random(), client, "account-a", false}, {server, random(), "account-a", false}, {server, client, "account-b", false}} {
		b, e := open(tc.s, tc.c, tc.a, blob)
		if (e == nil) != tc.ok {
			t.Fatalf("decryption success=%v want %v", e == nil, tc.ok)
		}
		if tc.ok && string(b) != "app-secret" {
			t.Fatal("wrong plaintext")
		}
	}
}
