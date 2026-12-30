package wpcli

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// decodeOutput decodes the JSON array or object (open is '[' or '{') in
// wp-cli's output into v, a pointer. With the site's plugins and theme
// loaded, anything they print ends up around it: notices, stray HTML, a
// log line starting with "[30-Dec-2026".
//
// The JSON is a value with nothing after it on its line. Failing that, as
// when a theme prints something as WordPress shuts down, it's the first
// one that decodes to something: an empty one could be the "[]" of a
// notice, and would read as a site without plugins.
func decodeOutput(output string, open byte, v any) error {
	target := reflect.ValueOf(v).Elem()
	var firstErr error
	for _, wholeLine := range []bool{true, false} {
		for i := 0; i < len(output); i++ {
			if output[i] != open {
				continue
			}
			candidate := reflect.New(target.Type())
			dec := json.NewDecoder(strings.NewReader(output[i:]))
			if err := dec.Decode(candidate.Interface()); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			end := i + int(dec.InputOffset())
			rest, _, _ := strings.Cut(output[end:], "\n")
			value := candidate.Elem()
			empty := value.IsZero() || value.Kind() == reflect.Slice && value.Len() == 0
			// An empty list alone on its line is a real answer. An empty
			// object never is: it's part of a notice or of a cut-off one.
			if wholeLine && (strings.TrimSpace(rest) != "" || empty && open == '{') || !wholeLine && empty {
				// Not it, and neither is anything inside it.
				i = end - 1
				continue
			}
			target.Set(value)
			return nil
		}
	}
	if firstErr != nil {
		return fmt.Errorf("no valid JSON found in output: %w", firstErr)
	}
	return fmt.Errorf("no valid JSON found in output")
}
