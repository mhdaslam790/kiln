package migrate

import (
	"reflect"
	"testing"
)

func TestParseSchemaTagKeepsCommasInValues(t *testing.T) {
	for tag, want := range map[string]map[string]string{
		"null,limit:200":                        {"null": "", "limit": "200"},
		"sqltype:DECIMAL(10,2),null":            {"sqltype": "DECIMAL(10,2)", "null": ""},
		"sqltype:ENUM('a','b,c','it''s'),index": {"sqltype": "ENUM('a','b,c','it''s')", "index": ""},
		`sqltype:"order, status"`:               {"sqltype": `"order, status"`},
	} {
		if got := parseSchemaTag(tag); !reflect.DeepEqual(got, want) {
			t.Errorf("parseSchemaTag(%q) = %q, want %q", tag, got, want)
		}
	}
}
