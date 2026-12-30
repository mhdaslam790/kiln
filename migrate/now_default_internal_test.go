package migrate

import (
	"testing"

	"github.com/mhdaslam790/kiln/schema"
)

// Each server reports a "now" default its own way; diff treats them as one.
func TestIsNow(t *testing.T) {
	for _, s := range []string{"CURRENT_TIMESTAMP", "current_timestamp()", "CURRENT_TIMESTAMP(6)",
		"utc_timestamp(6)", "(sysutcdatetime())", "(getdate())", "now()", " (UTC_TIMESTAMP(3)) "} {
		if !isNow(schema.Raw(s)) {
			t.Errorf("%q is not now", s)
		}
	}
	for _, v := range []any{"CURRENT_TIMESTAMP", schema.Raw("now() - interval '1 day'"), schema.Raw("0"), nil} {
		if isNow(v) {
			t.Errorf("%#v is now", v)
		}
	}
}
