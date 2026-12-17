package v1alpha1

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOptionalJobDefaultsAndJoblessRules(t *testing.T) {
	for _, tc := range []struct {
		input, job string
		omitted    bool
	}{
		{`{"name":"metric"}`, AllJobs, true},
		{`{"name":"metric","job":""}`, "", false}, {`{"name":"metric","job":"exporter"}`, "exporter", false},
	} {
		var family FamilyRef
		if err := json.Unmarshal([]byte(tc.input), &family); err != nil {
			t.Fatal(err)
		}
		var series SeriesRef
		if err := json.Unmarshal([]byte(tc.input), &series); err != nil {
			t.Fatal(err)
		}
		if family.Job != tc.job || series.Job != tc.job {
			t.Fatalf("%s: wrong job", tc.input)
		}
		for _, value := range []any{family, series} {
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), `"job"`) == tc.omitted {
				t.Fatalf("incorrect default export: %s", encoded)
			}
			var roundtrip FamilyRef
			if err = json.Unmarshal(encoded, &roundtrip); err != nil {
				t.Fatal(err)
			}
			if roundtrip.Job != tc.job {
				t.Fatalf("job identity lost: %s", encoded)
			}
		}
	}
}

func TestWildcardJobSyntaxIsRejected(t *testing.T) {
	for _, input := range []string{
		`{"metric":{"name":"m","job":"*"}}`,
		`{"series":[{"name":"m","job":"*"}]}`,
		`{"metric":{"name":"m"},"where":{"info":"i","job":"*","keys":["node"]}}`,
		`{"series":[{"name":"m","where":{"info":"i","job":"*","keys":["node"]}}]}`,
		`{"metric":{"name":"m"},"enrich":{"info":"i","job":"*","keys":["node"],"labels":["os"]}}`,
		`{"metric":{"name":"m"},"enrich":{"sources":[{"name":"i","job":"*"}],"keys":["node"],"labels":["os"]}}`,
	} {
		var spec ChartSpec
		err := json.Unmarshal([]byte(input), &spec)
		if err == nil {
			err = spec.Validate()
		}
		if err == nil || !strings.Contains(err.Error(), "omit job") {
			t.Errorf("%s: %v", input, err)
		}
	}
}

func TestSourceReferencesRejectUnknownFields(t *testing.T) {
	for _, target := range []any{&FamilyRef{}, &SeriesRef{}} {
		if err := json.Unmarshal([]byte(`{"name":"m","jbo":"node"}`), target); err == nil {
			t.Errorf("%T accepted a misspelled field", target)
		}
	}
}
