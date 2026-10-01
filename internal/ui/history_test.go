package ui

import (
	"testing"

	"dku/internal/dss"
)

func TestTheLastBundleCountsTheSavesAfterIt(t *testing.T) {
	project := []dss.Commit{
		{ID: "head", Time: 300},
		{ID: "b", Time: 200, Bundles: []dss.BundleTag{{ID: "v2", Time: 210}}},
		{ID: "older", Time: 100, Bundles: []dss.BundleTag{{ID: "v1"}}},
	}
	object := []dss.Commit{{ID: "x", Time: 250}, {ID: "y", Time: 150}}
	b := lastBundle(project, object)
	if b == nil || b.ID != "v2" || b.Commit != "b" || b.Since != 1 {
		t.Fatalf("bundle = %+v", b)
	}
	if lastBundle([]dss.Commit{{ID: "head"}}, object) != nil {
		t.Fatal("no tag, no bundle")
	}
}
