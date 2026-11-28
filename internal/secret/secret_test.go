package secret

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"testing"
)

func TestSealOpen(t *testing.T) {
	k := make([]byte, 32)
	rand.Read(k)
	b, err := NewBox(hex.EncodeToString(k))
	if err != nil {
		t.Fatal(err)
	}
	ct, err := b.Seal([]byte("kubeconfig"))
	if err != nil {
		t.Fatal(err)
	}
	pt, err := b.Open(ct)
	if err != nil || !bytes.Equal(pt, []byte("kubeconfig")) {
		t.Fatalf("roundtrip failed: %q %v", pt, err)
	}
	ct[len(ct)-1] ^= 1
	if _, err := b.Open(ct); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	if _, err := NewBox("short"); err == nil {
		t.Fatal("bad key accepted")
	}
}
