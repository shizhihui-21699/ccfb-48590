package planner

import (
	"example.com/cuiqing/internal/config"
	"example.com/cuiqing/internal/leaf"
	"example.com/cuiqing/internal/model"
	"fmt"
	"sort"
	"testing"
)

func TestDbg(t *testing.T) {
	in, _ := config.Load("../../testdata/input.json")
	opt := DefaultOptions()
	plots := map[string]*leaf.Model{}
	for _, p := range in.Plots {
		plots[p.ID] = leaf.New(p)
	}
	// room B occupancy timeline for B01 & B02
	for _, id := range []string{"B01", "B02", "B04"} {
		var bb model.Batch
		for _, b := range in.Batches {
			if b.ID == id {
				bb = b
			}
		}
		cs := generateCandidates(in, bb, plots[bb.Plot], opt)
		sort.SliceStable(cs, func(i, j int) bool { return cs[i].score > cs[j].score })
		fmt.Println("=== ", id, "top 6")
		for i, cc := range cs {
			if i > 5 {
				break
			}
			fmt.Printf(" room %s start %s bias %.1f hatch %s score %.1f tender %.3f\n", cc.room.ID, cc.start, cc.profile.Bias, cc.sim.HatchDay, cc.score, cc.tender)
		}
	}
}
