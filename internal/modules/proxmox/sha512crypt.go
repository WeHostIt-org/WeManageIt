package proxmox

import (
	"bytes"
	"crypto/rand"
	"crypto/sha512"
)

// SHA-512 crypt ("$6$"), the password hash every guest's /etc/shadow reads:
// bcrypt is missing from several distributions' libcrypt, such as older
// Debian and Red Hat releases.
// https://www.akkadia.org/drepper/SHA-crypt.txt

const (
	cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	cryptRounds   = 5000
)

// hashPassword is password's hash with a random salt.
func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	for i, b := range salt {
		salt[i] = cryptAlphabet[b&63]
	}
	return sha512Crypt([]byte(password), salt), nil
}

// sha512Crypt is the specification's algorithm with its default 5000
// rounds, for a salt of up to 16 characters.
func sha512Crypt(password, salt []byte) string {
	sum := func(parts ...[]byte) []byte {
		h := sha512.New()
		for _, p := range parts {
			h.Write(p)
		}
		return h.Sum(nil)
	}
	// fill repeats a digest to n bytes.
	fill := func(digest []byte, n int) []byte {
		return bytes.Repeat(digest, n/len(digest)+1)[:n]
	}
	b := sum(password, salt, password)
	in := append(append(append([]byte{}, password...), salt...), fill(b, len(password))...)
	for n := len(password); n > 0; n >>= 1 {
		if n&1 != 0 {
			in = append(in, b...)
		} else {
			in = append(in, password...)
		}
	}
	a := sum(in)
	p := fill(sum(bytes.Repeat(password, len(password))), len(password))
	s := fill(sum(bytes.Repeat(salt, 16+int(a[0]))), len(salt))
	for i := range cryptRounds {
		parts := make([][]byte, 0, 4)
		if i&1 != 0 {
			parts = append(parts, p)
		} else {
			parts = append(parts, a)
		}
		if i%3 != 0 {
			parts = append(parts, s)
		}
		if i%7 != 0 {
			parts = append(parts, p)
		}
		if i&1 != 0 {
			parts = append(parts, a)
		} else {
			parts = append(parts, p)
		}
		a = sum(parts...)
	}
	out := append([]byte("$6$"), salt...)
	out = append(out, '$')
	encode := func(x, y, z byte, n int) {
		for v := uint(x)<<16 | uint(y)<<8 | uint(z); n > 0; n-- {
			out = append(out, cryptAlphabet[v&63])
			v >>= 6
		}
	}
	// The digest's bytes go out in threes 21 apart, the order turning each
	// time.
	for x, y, z := 0, 21, 42; x != 63 && y != 63 && z != 63; x, y, z = y+1, z+1, x+1 {
		encode(a[x], a[y], a[z], 4)
	}
	encode(0, 0, a[63], 2)
	return string(out)
}
