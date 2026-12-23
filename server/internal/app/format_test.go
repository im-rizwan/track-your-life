package app_test

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// phone is a small copy of what the app does with keys, written from FORMAT.md. It exists only here,
// in the tests: the server itself has no code that could lock or open anything.
type phone struct {
	vault      []byte // 16 bytes
	accountKey []byte
	number     int
}

func derive(key []byte, purpose string, n int) []byte {
	out, err := hkdf.Key(sha256.New, key, nil, "muhasabah/v1/"+purpose, n)
	if err != nil {
		panic(err)
	}
	return out
}

func u32(n int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(n)) }

func tie(what string, parts ...[]byte) []byte {
	out := append([]byte("muhasabah/v1/"+what), 0)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func gcm(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return g
}

func lock(key, nonce, plain, tied []byte) []byte {
	return gcm(key).Seal(append([]byte{1}, nonce...), nonce, plain, tied)
}

func open(key, box, tied []byte) ([]byte, error) {
	return gcm(key).Open(nil, box[1:13], box[13:], tied)
}

func (p phone) idKey() []byte { return derive(p.accountKey, "ids", 32) }

func (p phone) recordID(name string) []byte {
	mac := hmac.New(sha256.New, p.idKey())
	mac.Write([]byte(name))
	return mac.Sum(nil)[:16]
}

func (p phone) lockRecord(name, text string, atLeast int, nonce []byte) []byte {
	size := 4096
	for size < len(text)+33 || size < atLeast {
		size *= 4
	}
	plain := make([]byte, size-29)
	copy(plain, u32(len(text)))
	copy(plain[4:], text)
	return lock(derive(p.accountKey, "records", 32), nonce, plain, tie("record", p.vault, p.recordID(name), u32(p.number)))
}

func (p phone) openRecord(id, box []byte, number int) (string, error) {
	plain, err := open(derive(p.accountKey, "records", 32), box, tie("record", p.vault, id, u32(number)))
	if err != nil {
		return "", err
	}
	return string(plain[4 : 4+binary.BigEndian.Uint32(plain)]), nil
}

func (p phone) wrap(what string, with, secret []byte, number int) []byte {
	return lock(with, random(12), secret, tie(what, p.vault, u32(number)))
}

// The made-up values that phones and browsers are checked with have to come out here too, or these
// tests would show something about another format.
func TestTheAgreedFormat(t *testing.T) {
	raw, err := os.ReadFile("testdata/format-test-values.json")
	must(t, err)
	var f struct {
		VaultID string
		Keys    []struct {
			KeyNumber                                                         int
			AccountKey, RecordKey, IDKey, WrapKey, WriteToken, WriteTokenHash string
		}
		RecordIDs []struct {
			KeyNumber int
			Name, ID  string
		}
		Records []struct {
			Name, Nonce, JSON, BoxSha256 string
			KeyNumber, Letters, AtLeast  int
		}
		Wraps []struct {
			For, WithKey, Secret, Nonce, Box string
			KeyNumber                        int
		}
		TransferCode struct{ Bytes, ID, Key string }
		RecoveryCode struct{ Bytes, Key string }
	}
	must(t, json.Unmarshal(raw, &f))
	un64 := func(s string) []byte { b, err := base64.StdEncoding.DecodeString(s); must(t, err); return b }
	unhex := func(s string) []byte {
		b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
		must(t, err)
		return b
	}
	same := func(what string, got []byte, want string) {
		t.Helper()
		if base64.StdEncoding.EncodeToString(got) != want {
			t.Error(what, "is different")
		}
	}

	w := start(t)
	who := w.person()
	phones := []phone{}
	for i, x := range f.Keys {
		p := phone{unhex(f.VaultID), un64(x.AccountKey), x.KeyNumber}
		phones = append(phones, p)
		same("record key", derive(p.accountKey, "records", 32), x.RecordKey)
		same("id key", p.idKey(), x.IDKey)
		same("wrap key", derive(p.accountKey, "wrap", 32), x.WrapKey)
		same("write token", derive(p.accountKey, "write", 32), x.WriteToken)
		k := key{x.KeyNumber, x.WriteToken}
		same("the server's hash of the write token", un64(k.hash()), x.WriteTokenHash)

		// And the server takes all of it.
		put, with := setup(f.VaultID, k), k
		if i > 0 {
			who.typesPassword()
			put["replaces"], put["previousWrap"], with = i, wrap(), key{f.Keys[i-1].KeyNumber, f.Keys[i-1].WriteToken}
		}
		if a := who.send("PUT", "/api/v2/vault", put, with.header()); a.status != 200 && a.status != 201 {
			t.Fatal(a.raw)
		}
	}
	for _, x := range f.RecordIDs {
		if base64.RawURLEncoding.EncodeToString(phones[x.KeyNumber-1].recordID(x.Name)) != x.ID {
			t.Error("the id of", x.Name, "is different")
		}
	}
	last := key{f.Keys[1].KeyNumber, f.Keys[1].WriteToken}
	for _, x := range f.Records {
		text := x.JSON
		if x.Letters > 0 {
			text = `{"n":"` + x.Name + `","c":1,"d":{"pad":"` + strings.Repeat("a", x.Letters) + `"}}`
		}
		box := phones[x.KeyNumber-1].lockRecord(x.Name, text, x.AtLeast, unhex(x.Nonce))
		if sum := sha256.Sum256(box); hex.EncodeToString(sum[:]) != x.BoxSha256 {
			t.Error("the box of", x.Name, "is different")
		}
		who.save(last, change(newID(), 0, last, base64.StdEncoding.EncodeToString(box))).saved()
	}
	for _, x := range f.Wraps {
		got := lock(un64(x.WithKey), unhex(x.Nonce), un64(x.Secret), tie(x.For, phones[0].vault, u32(x.KeyNumber)))
		same(x.For, got, x.Box)
	}
	same("recovery key", derive(un64(f.RecoveryCode.Bytes), "recovery/"+f.VaultID, 32), f.RecoveryCode.Key)
	same("transfer key", derive(un64(f.TransferCode.Bytes), "transfer-box/"+f.VaultID, 32), f.TransferCode.Key)
	if base64.RawURLEncoding.EncodeToString(derive(un64(f.TransferCode.Bytes), "transfer-id/"+f.VaultID, 16)) != f.TransferCode.ID {
		t.Error("transfer id is different")
	}
}
