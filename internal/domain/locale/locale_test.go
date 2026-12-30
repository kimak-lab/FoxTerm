package locale

import (
	"regexp"
	"slices"
	"testing"
)

func TestResolve(t *testing.T) {
	for _, c := range []struct {
		choice Lang
		system string
		want   Lang
	}{
		{System, "id_ID.UTF-8", Indonesian},
		{System, "id-ID", Indonesian},
		{System, "in_ID", Indonesian},
		{System, "id.UTF-8", Indonesian},
		{System, "en_US.UTF-8", English},
		{System, "de_DE", English},
		{System, "ie", English},
		{System, "C", English},
		{System, "", English},
		{"", "id_ID", Indonesian},
		{English, "id_ID", English},
		{Indonesian, "en_US", Indonesian},
	} {
		if got := Resolve(c.choice, c.system); got != c.want {
			t.Errorf("%q on %q: %q, want %q", c.choice, c.system, got, c.want)
		}
	}
}

func TestT(t *testing.T) {
	for got, want := range map[string]string{
		T(English, "%d sessions need you", 2):          "2 sessions need you",
		T(Indonesian, "%d sessions need you", 2):       "2 session menunggu Anda",
		T(Indonesian, "Open window"):                   "Buka jendela",
		T(Indonesian, "a text without a translation"):  "a text without a translation",
		T("", "Open window"):                           "Open window",
		T(Indonesian, "%s on %s", "Codex", "laptop"):   "Codex di laptop",
		T(English, "100% of nothing is put in here"):   "100% of nothing is put in here",
		T(Indonesian, "%s has finished", "shop/100%s"): "shop/100%s sudah selesai",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// A translation has to take the same arguments as the English text.
func TestPlaceholders(t *testing.T) {
	verbs := func(text string) []string {
		found := regexp.MustCompile(`%[a-z]`).FindAllString(text, -1)
		slices.Sort(found)
		return found
	}
	for english, translated := range indonesian {
		if !slices.Equal(verbs(english), verbs(translated)) {
			t.Errorf("%q: %q does not take the same arguments", english, translated)
		}
	}
}
