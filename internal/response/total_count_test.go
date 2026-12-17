package response

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestParseTotalCountStrict(t *testing.T) {
	for _, bad := range []string{"", "{}", `{"count":null}`, `{"count":-1}`, `{"count":1.5}`, `{"count":"abc"}`, `{"count":0`, "{\"count\":1}\n{}"} {
		if _, err := ParseTotalCount(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted invalid count %q", bad)
		}
	}
	const zero = "{\"count\":\"0\"}\n"
	if got, err := ParseTotalCount(strings.NewReader(zero)); got != 0 || err != nil {
		t.Errorf("valid empty result: %d, %v", got, err)
	}
	if _, err := ParseTotalCount(io.MultiReader(strings.NewReader(zero), iotest.ErrReader(io.ErrUnexpectedEOF))); err == nil {
		t.Error("accepted a truncated count response")
	}
}
