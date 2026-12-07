package labelpolicy

import "testing"

func TestMergeLabels(t *testing.T) {
	labels := map[string]string{"instance": "one", "name": "Kitchen"}
	if MergeLabels(labels, map[string]string{"instance": "one", "name": "", "slot": "ota_0"}) {
		t.Fatal("complementary labels conflict")
	}
	if labels["name"] != "Kitchen" || labels["slot"] != "ota_0" {
		t.Fatalf("lost complementary labels: %v", labels)
	}
	if !MergeLabels(labels, map[string]string{"slot": "ota_1"}) {
		t.Fatal("different nonempty values must conflict")
	}
}
