package control

import "testing"

func TestNotificationExamples(t *testing.T) {
	for k, spec := range noticeCatalog {
		for _, field := range spec.Fields {
			if noticeExamples[field] == "" {
				t.Errorf("no example for %s/%s", k, field)
			}
		}
	}
}
