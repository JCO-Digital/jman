package wpcli

import "testing"

func TestDecodeOutput(t *testing.T) {
	type item struct {
		Name string `json:"name"`
	}
	const list = `[{"name":"a"},{"name":"b"}]`
	tests := []struct {
		name, output string
		want         int // items, or -1 for an error
	}{
		{"plain", list, 2},
		{"empty list", "[]\n", 0},
		{"notice before", "Notice: Undefined index in x.php on line 3\n" + list, 2},
		{"brackets in a notice", "PHP Warning: [] operator not supported for $x[0]\n" + list + "\n", 2},
		{"log line before", "[30-Dec-2026 12:00:00 UTC] PHP Notice: x\n" + list, 2},
		{"after unfinished HTML", "<!-- theme -->" + list, 2},
		{"output after", list + "\nWarning: x[1]\n", 2},
		{"output on the same line", list + "<!-- cached -->", 2},
		{"only a notice", "Warning: [] operator not supported", -1},
		{"nothing", "", -1},
		{"cut off", `[{"name":"a"},{"na`, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []item
			err := decodeOutput(tt.output, '[', &got)
			if tt.want == -1 {
				if err == nil {
					t.Errorf("decoded %+v, want an error", got)
				}
				return
			}
			if err != nil || len(got) != tt.want {
				t.Errorf("got %+v, %v; want %d items", got, err, tt.want)
			}
		})
	}

	var obj item
	if err := decodeOutput("Notice: {x}\n{\"name\":\"a\"}\n", '{', &obj); err != nil || obj.Name != "a" {
		t.Errorf("object = %+v, %v", obj, err)
	}
	for _, out := range []string{`{"other":{"x":1}`, "Notice: {}\n", ""} {
		if err := decodeOutput(out, '{', &obj); err == nil {
			t.Errorf("%q decoded to %+v, want an error", out, obj)
		}
	}
}
