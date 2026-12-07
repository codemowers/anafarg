package compile

import (
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
)

func TestClassicHistogramWithoutSumStillSupportsDistributionAndQuantiles(t *testing.T) {
	for _, count := range []bool{false,true} {
		names:=map[string]bool{"signal_dbm_bucket":true,"signal_dbm_count":count}
		family:=catalog.Infer("node","signal_dbm",names,nil)
		if family.Kind!=catalog.KindHeatmap || family.MeanAvailable { t.Fatalf("invalid discovery: %+v",family) }
		cat:=testCatalog();cat.Families["node"][family.Name]=family
		spec:=&v1alpha1.ChartSpec{Metric:&v1alpha1.FamilyRef{Job:"node",Name:family.Name}}
		q:=0.5
		for _, view:=range []string{"","quantile","mean"} {
			spec.View=view;spec.Quantile=nil;if view=="quantile" {spec.Quantile=&q}
			p,err:=Compile(&Request{Spec:spec,Catalog:cat,Scope:Scope{All:true},Step:time.Minute})
			if view=="mean" { if err==nil || !strings.Contains(err.Error(),"_sum and _count") { t.Fatalf("missing sum must reject average: %v",err) };continue }
			if err!=nil { t.Fatal(err) }
			if strings.Contains(p.Queries[0].Expr,"_sum") || strings.Contains(p.Queries[0].Expr,"_count") { t.Fatal(p.Queries[0].Expr) }
			if view=="quantile" && !strings.Contains(p.Queries[0].Expr,"histogram_quantile(0.5") { t.Fatal(p.Queries[0].Expr) }
		}
		names["signal_dbm_sum"],names["signal_dbm_count"]=true,true
		if !catalog.Infer("node","signal_dbm",names,nil).MeanAvailable { t.Fatal("complete histogram should allow average") }
	}
}

func TestCountdownCompilesRemainingTimeAndFiltersUnsetTimestamp(t *testing.T) {
	cat:=testCatalog();cat.Families["node"]["next_fetch_timestamp_seconds"]=&catalog.Family{Job:"node",Name:"next_fetch_timestamp_seconds",Kind:catalog.KindLine,Timestamp:true,Unit:"seconds"}
	spec:=&v1alpha1.ChartSpec{Metric:&v1alpha1.FamilyRef{Job:"node",Name:"next_fetch_timestamp_seconds"},Render:"countdown"}
	p,err:=Compile(&Request{Spec:spec,Catalog:cat,Scope:Scope{All:true},Step:time.Minute})
	if err!=nil {t.Fatal(err)}
	if !p.Instant || p.Age || !strings.Contains(p.Queries[0].Expr,"> 0) - time()") {t.Fatalf("invalid countdown: %+v",p)}
}
