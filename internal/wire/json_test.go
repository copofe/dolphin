package wire

import (
	"strings"
	"testing"
)

func TestExplicitKeys(t *testing.T) {
	obj, err := Decode(strings.NewReader(`{"speed":0,"x":[{"a/b":null},{"a/b":false}],"~":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/speed", "/x/0/a~1b", "/x/1/a~1b", "/~0"} {
		if !obj.ExplicitKeys[p] {
			t.Fatal(p)
		}
	}
	for _, s := range []string{`{"x":[{"k":1,"k":2}]}`, `{"one":1} {}`, `[]`, `{}` + "x", `{"x":[}`, strings.Repeat(`{"x":`, 66) + "0" + strings.Repeat("}", 66)} {
		if _, err := Decode(strings.NewReader(s)); err == nil {
			t.Fatal("accepted", s)
		}
	}
}
