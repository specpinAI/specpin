package link

import "testing"

func TestParse(t *testing.T) {
	cases := map[string]string{
		"fenced": "Here you go:\n```json\n{\"items\":[{\"req\":\"O-1\"}]}\n```\nDone.",
		"bare":   `{"items":[{"req":"O-1"}]}`,
		"array":  `[{"req":"O-1"}]`,
		"prose":  `Sure! {"items": [{"req": "O-1"}]} Let me know.`,
	}
	for name, in := range cases {
		items, err := Parse(in)
		if err != nil || len(items) != 1 || items[0].Req != "O-1" {
			t.Errorf("%s: got %v, %v", name, items, err)
		}
	}
	if _, err := Parse("I could not find any links."); err == nil {
		t.Error("want an error for a reply with no JSON")
	}
}
