package vault

import "testing"

func TestDeriveKeyMatchesPythonReference(t *testing.T) {
	key, err := deriveKey("123456789", "abcsalt")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(key), "5d6b06a070e74f40"; got != want {
		t.Fatalf("key = %s, want %s", got, want)
	}
}

func TestDeriveKeyV2MatchesPythonReference(t *testing.T) {
	if got, want := string(deriveKeyV2("123456789")), "25f9e794323b4538"; got != want {
		t.Fatalf("key = %s, want %s", got, want)
	}
}
