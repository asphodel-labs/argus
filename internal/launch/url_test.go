package launch

import (
	"testing"

	"github.com/asphodel-labs/argus/internal/model"
)

func TestParseURL(t *testing.T) {
	repo, n, err := ParseURL("https://github.com/acme/api.v2/pull/7")
	if err != nil || repo != (model.Repo{Owner: "acme", Name: "api.v2"}) || n != 7 {
		t.Fatalf("ParseURL = %+v, %d, %v", repo, n, err)
	}
	for _, s := range []string{
		"",
		"http://github.com/acme/api/pull/7",
		"https://github.com/acme/api/pull/7/files",
		"https://github.com/acme/api/pull/07",
		"https://github.com/acme/api/pull/7\n",
		"https://github.com/acme/../pull/7",
		"https://github.com/acme/./pull/7",
		"https://github.com/ac_me/api/pull/7",
		"https://github.com/acme/api/issues/7",
		"https://github.com/acme/a'b/pull/7",
		"https://github.com/acme/api/pull/12345678901",
	} {
		if _, _, err := ParseURL(s); err == nil {
			t.Errorf("ParseURL(%q): no error", s)
		}
	}
}
