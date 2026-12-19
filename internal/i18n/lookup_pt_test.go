package i18n

import "testing"

// A regional variant goes to its own catalog when there is one, else to
// the base language.
func TestLookupVariants(t *testing.T) {
	for in, want := range map[string]string{"pt-BR": "pt-br", "pt_br": "pt-br", "pt-PT": "pt", "pt": "pt", "fr-CA": "fr", "de_AT": "de", "xx": "en", "": "en"} {
		if got := Lookup(in).Code; got != want {
			t.Errorf("Lookup(%q) = %q, want %q", in, got, want)
		}
	}
	for _, code := range []string{"pt", "pt-br"} {
		if len(Catalog(code)) != len(Catalog("fr")) {
			t.Errorf("%s: %d translations, fr has %d", code, len(Catalog(code)), len(Catalog("fr")))
		}
	}
}
