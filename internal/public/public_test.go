package public

import (
	"reflect"
	"strings"
	"testing"

	"github.com/bpfel/passcard/internal/content"
)

func TestPeriod(t *testing.T) {
	ym := func(s string) content.YearMonth { v, _ := content.ParseYearMonth(s); return v }
	to := func(s string) *content.YearMonth { v := ym(s); return &v }
	cases := []struct {
		from string
		to   *content.YearMonth
		lang string
		want string
	}{
		{"2025-02", nil, "en", "Feb 2025 – present"},
		{"2025-02", nil, "de", "Feb. 2025 – heute"},
		{"2019-09", to("2023-03"), "de", "Sept. 2019 – März 2023"},
		{"2014", to("2018"), "en", "2014 – 2018"},
		{"2020", to("2020"), "en", "2020"},
		{"2020-05", nil, "xx", "May 2020 – present"},
	}
	for _, c := range cases {
		if got := Period(ym(c.from), c.to, c.lang); got != c.want {
			t.Errorf("Period(%s, %v, %s) = %q, want %q", c.from, c.to, c.lang, got, c.want)
		}
	}
}

// The Public types must not grow a field that could carry Full-only data.
// If this fails, you added a field: make sure it is Public, then update the list.
func TestPublicEntryFields(t *testing.T) {
	var names []string
	typ := reflect.TypeOf(Entry{})
	for i := range typ.NumField() {
		names = append(names, typ.Field(i).Name)
	}
	if got, want := strings.Join(names, ","), "Title,Org,Place,Period,Summary,URL"; got != want {
		t.Errorf("public.Entry fields = %s, want %s", got, want)
	}
}
