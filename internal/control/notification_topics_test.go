package control

import "testing"

func TestMemberTopics(t *testing.T) {
	seen := map[string]bool{}
	for _, group := range memberTopics {
		for _, k := range group.Kinds {
			if seen[k] || noticeCatalog[k].Audience != "user" {
				t.Fatal(k)
			}
			seen[k] = true
		}
	}
	for k, v := range noticeCatalog {
		if k != "system.test" && v.Audience == "user" && !seen[k] {
			t.Fatal(k)
		}
	}
}
