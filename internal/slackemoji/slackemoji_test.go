package slackemoji

import "testing"

func TestReplace(t *testing.T) {
	for in, want := range map[string]string{
		"Thanks :slightly_smiling_face:":      "Thanks 🙂",
		":+1::skin-tone-2: on it":             "👍🏻 on it",
		":thumbsup::skin-tone-6:":             "👍🏿",
		":v::skin-tone-3:":                    "✌🏼",
		"Done :white_check_mark::tada:":       "Done ✅🎉",
		"Custom :our-logo: stays":             "Custom :our-logo: stays",
		"Unknown tone :+1::skin-tone-9: here": "Unknown tone 👍:skin-tone-9: here",
		"Time 10:30:45 and a:b":               "Time 10:30:45 and a:b",
		"No codes":                            "No codes",
		":our-logo::+1:":                      ":our-logo:👍",
	} {
		if got := Replace(in); got != want {
			t.Errorf("Replace(%q) = %q, want %q", in, got, want)
		}
	}
}
