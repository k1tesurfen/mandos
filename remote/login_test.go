package remote

import "testing"

func TestLoginNormalises(t *testing.T) {
	a := Login("u@Acme.Example", "")
	for _, b := range []string{Login("u@acme.example", "22"), Login("u@ACME.example", "")} {
		if a != b {
			t.Errorf("%q != %q — one account counted twice", a, b)
		}
	}
	if Login("u@acme.example", "2222") == a || Login("v@acme.example", "") == a {
		t.Error("different accounts merged")
	}
}
