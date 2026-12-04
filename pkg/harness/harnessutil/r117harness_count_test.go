package harnessutil

import (
	"runtime"
	"testing"
)

func TestR117harnessCount(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s", runtime.GOOS)
	}
	ts := sets[0]
	for _, plan := range gmPlans {
		prof := gmProfile1(t, plan.prof)
		env := gmNewEnv(t, ts, prof, plan.scen)
		env.skipDecision, env.skipProbe = true, plan.api == "write"
		census := gmCensus(t, env, plan.api)
		lay := gmBuild(env.base, prof, plan.scen)
		cases := gmGenerate(lay, plan.api, census, map[string]int{})
		cells := map[string]bool{}
		for _, c := range cases {
			cells[c.label] = true
		}
		sm := gmSample(cases, census, gmCap(plan.cap), gmSeed, gmStratifyPlan(plan))
		t.Logf("%s/%s/%s: generated=%d cells=%d defaultSample=%d cap=%d", plan.prof, plan.scen.name, plan.api, len(cases), len(cells), len(sm), gmCap(plan.cap))
		gmForceRemove(lay.root)
	}
}
