package prom

import (
	"encoding/json"
	"testing"
)

func TestDecodeNativeHistograms(t *testing.T) {
	body := `{"resultType":"matrix","result":[{"metric":{"job":"a"},"histograms":[[1700000000,{"count":"3","sum":"1.5","buckets":[[0,"0.5","1","1"],[0,"1","2","2"]]}]]}]}`
	var r rawResult
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatal(err)
	}
	s, err := decodeResult(r)
	if err != nil {
		t.Fatal(err)
	}
	h := s[0].Histograms[0]
	if h.T != 1700000000000 || h.Count != 3 || len(h.Buckets) != 2 || h.Buckets[1].Upper != 2 || h.Buckets[1].Count != 2 {
		t.Fatalf("decoded %+v", h)
	}
}
