package launch

import (
	"fmt"
	"regexp"
	"strconv"

	"github.com/asphodel-labs/argus/internal/model"
)

// prURL matches a GitHub PR link and nothing else.
var prURL = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9-]+)/([A-Za-z0-9._-]+)/pull/([1-9][0-9]{0,9})$`)

// ParseURL returns the repository and the number of the GitHub PR link s.
// The link can come from another person, for example from a chat message,
// so ParseURL accepts only the strict form
// https://github.com/<owner>/<repo>/pull/<n>.
func ParseURL(s string) (model.Repo, int, error) {
	m := prURL.FindStringSubmatch(s)
	if m == nil || m[2] == "." || m[2] == ".." {
		return model.Repo{}, 0, fmt.Errorf("%q is not a GitHub PR link", s)
	}
	n, err := strconv.Atoi(m[3])
	if err != nil {
		return model.Repo{}, 0, fmt.Errorf("%q is not a GitHub PR link: %w", s, err)
	}
	return model.Repo{Owner: m[1], Name: m[2]}, n, nil
}
