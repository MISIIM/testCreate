package auth

import "testing"

// Equal passwords have different salted hashes, so a migration cannot infer
// that two existing roster passwords match by comparing their hash strings.
func TestSaltedPasswordsCannotBeComparedAsStrings(t *testing.T) {
	const password = "example-password"
	first, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("password hashes must use independently generated salts")
	}
	if !VerifyPassword(first, password) || !VerifyPassword(second, password) {
		t.Fatal("both hashes should verify the same password")
	}
	if VerifyPassword(first, "different-password") || VerifyPassword(second, "different-password") {
		t.Fatal("a different password must not verify")
	}
}
