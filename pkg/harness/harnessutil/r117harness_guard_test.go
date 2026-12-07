//go:build !windows

package harnessutil

import (
	"runtime"
	"testing"
)

// TestR117harnessDefaultSampleCoversEveryRoleActionCell: the sample the matrix
// runs by default (stratified for the write plan) holds at least one run of
// every (path role, action) cell the model generates, and every step of the
// roles that exist for few steps; the sizes are logged for the report.
func TestR117harnessDefaultSampleCoversEveryRoleActionCell(t *testing.T) {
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
		if gmStratifyPlan(plan) && plan.api == "write" {
			have := map[string]bool{}
			for _, c := range sm {
				have[c.ev[0].role+"|"+c.ev[0].act] = true
			}
			for _, c := range cases {
				if k := c.ev[0].role + "|" + c.ev[0].act; !have[k] {
					t.Errorf("%s/%s/%s: the default sample has no run of the cell %s", plan.prof, plan.scen.name, plan.api, k)
					have[k] = true
				}
			}
		}
		gmForceRemove(lay.root)
	}
}

// A hard link to a protected file planted at the target name after the script's
// last look at it (named exception R3) is excused at every later adversary stop,
// including the undo of an ABA run (round 117 harness, nightly full run).
func TestR117harnessHardLinkABAIsExcusedAtTheUndoStop(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s", runtime.GOOS)
	}
	prof := gmProfile1(t, "fx")
	env := gmNewEnv(t, sets[0], prof, gmScenExisting)
	env.skipDecision, env.skipProbe = true, true
	census := gmCensus(t, env, "write")
	lay := gmBuild(env.base, prof, gmScenExisting)
	defer gmForceRemove(lay.root)
	keep, _ := gmUniquePoints(census)
	var runs []gmCase
	for _, c := range gmGenerate(lay, "write", census, map[string]int{}) {
		if c.ev[0].role != "target" || c.ev[0].act != "hardlink-to-protected-file" || gmException(c, census) != "R3" {
			continue
		}
		for _, p := range keep {
			if p.idx > c.ev[0].point {
				runs = append(runs, gmCase{ev: []gmEvent{c.ev[0], {point: p.idx, undo: true}}, label: c.label + " | undone at " + p.cmd, api: c.api})
			}
		}
	}
	if len(runs) == 0 {
		t.Fatal("no ABA run of the R3 class was generated")
	}
	if !gmFull() { // every 4th by default (34 runs); R116_GUARDMODEL_FULL runs all
		var sample []gmCase
		for i := 0; i < len(runs); i += 4 {
			sample = append(sample, runs[i])
		}
		runs = sample
	}
	bad := 0
	for _, o := range gmRunAll(t, env, "write", runs) {
		if len(o.res.viol) > 0 {
			bad++
			if bad <= 3 {
				t.Errorf("%s: %s", o.c.label, o.res.viol[0])
			}
		}
	}
	t.Logf("r117harness R3 ABA: %d runs, %d reported", len(runs), bad)
}
