package nzb

import (
	"slices"
	"testing"
)

func TestCheckArticlesIncludesPAR2IndexAndEvenSample(t *testing.T) {
	raw := []byte(`<nzb>
	<file subject="&quot;archive.part1.rar&quot; yEnc"><segments>
	  <segment number="1">a@fixture</segment><segment number="2">b@fixture</segment>
	  <segment number="3">c@fixture</segment><segment number="4">d@fixture</segment>
	</segments></file>
	<file subject="&quot;archive.vol01+02.par2&quot; yEnc"><segments>
	  <segment number="1">v1@fixture</segment><segment number="2">v2@fixture</segment>
	</segments></file>
	<file subject="&quot;archive.PAR2&quot; yEnc"><segments>
	  <segment number="1">p1@fixture</segment><segment number="2">p2@fixture</segment>
	  <segment number="3">a@fixture</segment>
	</segments></file>
	</nzb>`)
	nzb, err := Normalize(raw, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		full bool
		pct  float64
		min  int
		want []string
	}{
		{"mandatory only", false, 0, 0, []string{"p1@fixture", "p2@fixture", "a@fixture"}},
		{"minimum spreads the sample", false, 10, 2, []string{"p1@fixture", "p2@fixture", "a@fixture", "c@fixture", "v1@fixture"}},
		{"percentage applies to the remainder", false, 60, 1, []string{"p1@fixture", "p2@fixture", "a@fixture", "b@fixture", "d@fixture", "v2@fixture"}},
		{"full", true, 0, 0, []string{"p1@fixture", "p2@fixture", "a@fixture", "b@fixture", "c@fixture", "d@fixture", "v1@fixture", "v2@fixture"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ids, err := CheckArticles(nzb.Bytes, tt.full, tt.pct, tt.min)
			if err != nil || !slices.Equal(ids, tt.want) {
				t.Fatalf("CheckArticles = %v, %v; want %v", ids, err, tt.want)
			}
		})
	}
}
