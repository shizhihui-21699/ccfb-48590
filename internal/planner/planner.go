// Package planner 是催青排程核心。
//
// 硬约束:
//   - 一间催青室同一天只能有一个温度设定;两批若共用一间室,它们在
//     所有重叠日上的温度差不得超过 0.5℃。
//   - 一间室同时容纳的卵量不得超过其容量。
//   - 二化性品种的点青期、转青期温度须 ≥ 24℃、光照 ≥ 16h,否则会产不越年卵。
//
// 软约束(转为打分):
//   - 发蚁日桑叶要够嫩、够量;同一乡同一天的发蚁用叶量不超过该乡可采量。
//   - 同一乡同一天的发蚁批数不超过领种能力;超出时按“保护分”决定保住哪批。
//   - 入室日尽量贴近出库日,温度偏移尽量小。
//
// 流程:先按优先级贪心落位,再做领种高峰改派,最后汇总并检查约束。
package planner

import (
	"fmt"
	"sort"

	"example.com/cuiqing/internal/config"
	"example.com/cuiqing/internal/leaf"
	"example.com/cuiqing/internal/model"
	"example.com/cuiqing/internal/physio"
)

// Options 是排程参数。
type Options struct {
	HatchPeakBatches int     // 每乡每日最多发蚁批数
	HatchCapSheets   int     // 每乡每日最多发蚁卵量(张),0=不限
	MinTender        float64 // 发蚁日桑叶嫩度下限
	Biases           []float64
	MaxStartDelay    int // 相对出库日最多推迟入室几天
	SearchDays       int
}

// DefaultOptions 返回默认值。
func DefaultOptions() Options {
	return Options{
		HatchPeakBatches: 3,
		MinTender:        0.75,
		Biases:           []float64{-1.5, -0.75, 0, 0.75, 1.5},
		MaxStartDelay:    6,
		SearchDays:       60,
	}
}

// candidate 是一批种的一个候选方案。
type candidate struct {
	batch   model.Batch
	plot    *leaf.Model
	room    model.Room
	start   model.Day
	profile physio.Profile
	sim     physio.Result
	score   float64
	needKg  float64
	leafKg  float64
	tender  float64
	hasLeaf bool
	leafOK  bool
}

// timetable 记录已落位的占用。
type timetable struct {
	roomSheets map[string]map[model.Day]int
	roomTemp   map[string]map[model.Day][]float64
	plotSheets map[string]map[model.Day]int
	plotLeaf   map[string]map[model.Day]float64
	hatchN     map[string]map[model.Day]int
}

func newTimetable() *timetable {
	return &timetable{
		roomSheets: map[string]map[model.Day]int{},
		roomTemp:   map[string]map[model.Day][]float64{},
		plotSheets: map[string]map[model.Day]int{},
		plotLeaf:   map[string]map[model.Day]float64{},
		hatchN:     map[string]map[model.Day]int{},
	}
}

// compatible 检查硬约束:同室同日的温度相容与卵量容量。
// 桑叶与领种能力是软约束,交由打分与改派处理,不在这里硬性拒绝,
// 否则会把“只好挤一天”的批次直接丢弃,反而看不到真实的领种压力。
func (t *timetable) compatible(c *candidate, opt Options) (bool, string) {
	if len(c.sim.Days) == 0 {
		return false, "无日程"
	}
	for _, d := range c.sim.Days {
		if c.room.CapacitySheets > 0 {
			cur := t.roomSheets[c.room.ID][d.Day]
			if cur+c.batch.Sheets > c.room.CapacitySheets {
				return false, fmt.Sprintf("%s 该室张数 %d+%d 超容量 %d", d.Day, cur, c.batch.Sheets, c.room.CapacitySheets)
			}
		}
		for _, tp := range t.roomTemp[c.room.ID][d.Day] {
			if abs(tp-d.Params.Temp) > 0.5 {
				return false, fmt.Sprintf("%s 该室已有 %.1f℃ 设定,与本批 %.1f℃ 冲突", d.Day, tp, d.Params.Temp)
			}
		}
	}
	return true, ""
}

// hatchFits 检查把 c 放到目标发蚁日后,该乡当日是否仍在领种能力内。
func (t *timetable) hatchFits(c *candidate, opt Options) bool {
	day := c.sim.HatchDay
	if n := t.hatchN[c.batch.Plot][day]; n+1 > opt.HatchPeakBatches {
		return false
	}
	if opt.HatchCapSheets > 0 {
		if e := t.plotSheets[c.batch.Plot][day]; e+c.batch.Sheets > opt.HatchCapSheets {
			return false
		}
	}
	return true
}

func (t *timetable) commit(c *candidate) {
	for _, d := range c.sim.Days {
		incI(t.roomSheets, c.room.ID, d.Day, c.batch.Sheets)
		incF(t.roomTemp, c.room.ID, d.Day, d.Params.Temp)
	}
	incF2(t.plotLeaf, c.batch.Plot, c.sim.HatchDay, c.needKg)
	incI(t.plotSheets, c.batch.Plot, c.sim.HatchDay, c.batch.Sheets)
	incI(t.hatchN, c.batch.Plot, c.sim.HatchDay, 1)
}

func (t *timetable) remove(c *candidate) {
	for _, d := range c.sim.Days {
		decI(t.roomSheets, c.room.ID, d.Day, c.batch.Sheets)
		decF(t.roomTemp, c.room.ID, d.Day, d.Params.Temp)
	}
	incF2(t.plotLeaf, c.batch.Plot, c.sim.HatchDay, -c.needKg)
	decI(t.plotSheets, c.batch.Plot, c.sim.HatchDay, c.batch.Sheets)
	decI(t.hatchN, c.batch.Plot, c.sim.HatchDay, 1)
}

// Plan 生成排程。
func Plan(in *config.Input, opt Options) (*model.Schedule, error) {
	applyDefaults(&opt)

	plots := map[string]*leaf.Model{}
	for _, p := range in.Plots {
		plots[p.ID] = leaf.New(p)
	}

	var from, to model.Day
	for i, b := range in.Batches {
		if i == 0 || b.OutDate.Before(from) {
			from = b.OutDate
		}
		if i == 0 || to.Before(b.OutDate) {
			to = b.OutDate
		}
	}
	to = to.Add(opt.SearchDays)

	sched := &model.Schedule{HorizonFrom: from, HorizonTo: to}
	tt := newTimetable()

	order := append([]model.Batch(nil), in.Batches...)
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].Priority != order[j].Priority {
			return order[i].Priority > order[j].Priority
		}
		if order[i].Sheets != order[j].Sheets {
			return order[i].Sheets > order[j].Sheets
		}
		return !order[j].OutDate.Before(order[i].OutDate)
	})

	placed := map[string]*candidate{}
	var unplaced []model.Batch
	// 第一轮:按优先级落位,打分包含“当前时间表的拥挤度”,避免把同乡同日的
	// 名额和前后的室时间用光。
	for _, b := range order {
		cands := generateCandidates(in, b, plots[b.Plot], opt)
		best := choose(cands, tt, opt)
		if best == nil {
			unplaced = append(unplaced, b)
			continue
		}
		tt.commit(best)
		placed[b.ID] = best
	}
	_ = unplaced

	// 第二轮:对落不下的批次,放宽入室推迟上限并允许同日超载(交给改派与告警处理),
	// 保证每一批都有明确归宿而不是直接消失。
	unplaced = retryUnplaced(in, opt, plots, tt, placed, unplaced)

	// 第三轮:局部改进。找出被推迟最久的批次,尝试把它前移;若它与某批冲突,
	// 再尝试把那一批后移或改派,只要能降低“最大推迟天数”就接受。反复若干轮。
	rebalance(in, opt, plots, tt, placed)

	// 领种高峰改派。
	notes := relievePeaks(in, opt, plots, tt, placed)

	// 输出。
	plans := make([]model.BatchPlan, 0, len(in.Batches))
	for _, b := range in.Batches {
		if c, ok := placed[b.ID]; ok {
			plans = append(plans, toBatchPlan(c))
		}
	}
	for _, b := range unplaced {
		sched.Conflicts = append(sched.Conflicts, model.Conflict{
			Day: b.OutDate, Kind: "capacity", Severity: "hard", BatchIDs: []string{b.ID},
			Detail: fmt.Sprintf("批次 %s(%s,%d 张)在所有催青室与入室日组合下都无法落位", b.ID, b.Variety, b.Sheets),
		})
	}
	sched.Batches = plans
	sched.Rooms = buildRoomDaily(plans, in, tt)
	sched.Notes = append(sched.Notes, notes...)
	sched.Conflicts = append(sched.Conflicts, inspect(plans, tt, opt)...)
	if len(plans) == 0 {
		return nil, fmt.Errorf("没有任何批次可以排程")
	}
	return sched, nil
}

// retryUnplaced 对第一轮落不下的批次,以更长的入室推迟窗口重新尝试。
func retryUnplaced(in *config.Input, opt Options, plots map[string]*leaf.Model, tt *timetable, placed map[string]*candidate, unplaced []model.Batch) []model.Batch {
	wide := opt
	wide.MaxStartDelay = opt.MaxStartDelay + 10
	var still []model.Batch
	for _, b := range unplaced {
		cands := generateCandidates(in, b, plots[b.Plot], wide)
		best := chooseWith(cands, tt, wide, true)
		if best == nil {
			still = append(still, b)
			continue
		}
		tt.commit(best)
		placed[b.ID] = best
	}
	return still
}

// rebalance 局部改进:反复找出“入室推迟最久”的批次,尝试把它前移到一个
// 更早且仍相容、桑叶合格的位置。若最久的批次也无法再前移,说明已到该
// 时间表能达到的下限,停止。这样能压低最坏情况下的推迟天数。
func rebalance(in *config.Input, opt Options, plots map[string]*leaf.Model, tt *timetable, placed map[string]*candidate) {
	for iter := 0; iter < len(placed)*3; iter++ {
		var worst *candidate
		for _, c := range placed {
			if worst == nil || c.start.Diff(c.batch.OutDate) > worst.start.Diff(worst.batch.OutDate) {
				worst = c
			}
		}
		if worst == nil {
			return
		}
		curDelay := worst.start.Diff(worst.batch.OutDate)
		if curDelay <= 0 {
			return
		}
		tt.remove(worst)

		// 枚举更早的可行候选,取最早的一个(同起点取高分)。
		cands := generateCandidates(in, worst.batch, worst.plot, opt)
		var pick *candidate
		for _, alt := range cands {
			d := alt.start.Diff(alt.batch.OutDate)
			if d >= curDelay {
				continue
			}
			if ok, _ := tt.compatible(alt, opt); !ok {
				continue
			}
			if alt.batch.Voltism == model.Bivoltine && !alt.sim.LateOK {
				continue
			}
			if alt.hasLeaf && !alt.leafOK {
				continue
			}
			if pick == nil || alt.start.Before(pick.start) ||
				(!pick.start.Before(alt.start) && alt.score > pick.score) {
				pick = alt
			}
		}
		if pick == nil {
			tt.commit(worst) // 无法改进,复原并结束
			return
		}
		tt.commit(pick)
		placed[worst.batch.ID] = pick
	}
}

func applyDefaults(opt *Options) {
	d := DefaultOptions()
	if opt.HatchPeakBatches <= 0 {
		opt.HatchPeakBatches = d.HatchPeakBatches
	}
	if len(opt.Biases) == 0 {
		opt.Biases = d.Biases
	}
	if opt.SearchDays <= 0 {
		opt.SearchDays = d.SearchDays
	}
	if opt.MaxStartDelay <= 0 {
		opt.MaxStartDelay = d.MaxStartDelay
	}
	if opt.MinTender <= 0 {
		opt.MinTender = d.MinTender
	}
}

func generateCandidates(in *config.Input, b model.Batch, plot *leaf.Model, opt Options) []*candidate {
	v := in.VarietyOf(b.Variety)
	var out []*candidate
	for _, room := range in.Rooms {
		if room.CapacitySheets > 0 && b.Sheets > room.CapacitySheets {
			continue
		}
		for sd := 0; sd <= opt.MaxStartDelay; sd++ {
			start := b.OutDate.Add(sd)
			for _, bias := range opt.Biases {
				p := physio.NewProfile(v).WithBias(bias)
				sim := physio.Simulate(p, start)
				c := &candidate{batch: b, plot: plot, room: room, start: start, profile: p, sim: sim}
				c.needKg = float64(b.Sheets) * b.LeafKgPerSheet
				c.score = scoreCandidate(c, opt)
				c.tender, c.leafKg, c.hasLeaf, c.leafOK = leafInfo(c, opt)
				out = append(out, c)
			}
		}
	}
	return out
}

func plottiness(c *candidate, opt Options) float64 {
	if c.plot == nil {
		return 0
	}
	t, ok := c.plot.Tender(c.sim.HatchDay)
	if !ok {
		return 0
	}
	return t
}

func hasLeafSeries(c *candidate) bool {
	if c.plot == nil {
		return false
	}
	_, ok := c.plot.Tender(c.sim.HatchDay)
	return ok
}

func leafAvailable(c *candidate, opt Options) float64 {
	if c.plot == nil {
		return 0
	}
	return c.plot.SuitableKg(c.sim.HatchDay, opt.MinTender)
}

func leafInfo(c *candidate, opt Options) (tender, avail float64, has, ok bool) {
	if !hasLeafSeries(c) {
		return 0, 0, false, false
	}
	t := plottiness(c, opt)
	a := c.plot.AvailableKg(c.sim.HatchDay) // 真实可采量,供现场核对
	return t, a, true, t >= opt.MinTender && c.plot.SuitableKg(c.sim.HatchDay, opt.MinTender) >= c.needKg
}

func scoreCandidate(c *candidate, opt Options) float64 {
	s := 0.0
	if c.batch.Voltism == model.Bivoltine && !c.sim.LateOK {
		s -= 2000
	}
	t, ok := 0.0, false
	if c.plot != nil {
		t, ok = c.plot.Tender(c.sim.HatchDay)
	}
	if !ok {
		s -= 600
	} else {
		s += 500 * t
		if t < opt.MinTender {
			s -= 1000 * (opt.MinTender - t)
		}
		// 叶量按“供需比”连续打分:够用则加分,不够则按缺口比例扣分。
		avail := c.plot.SuitableKg(c.sim.HatchDay, opt.MinTender)
		if avail > 0 {
			ratio := c.needKg / avail
			if ratio <= 1 {
				s += 120*(1-ratio) + 60
			} else {
				s -= 300 * (ratio - 1)
			}
		} else {
			s -= 200
		}
	}
	s -= 8 * float64(c.start.Diff(c.batch.OutDate))
	s -= 18 * abs(c.profile.Bias)
	if c.sim.HatchDay.Diff(c.start) < speciesDuration(c) {
		s -= 250
	}
	if c.sim.HatchDay.Before(c.batch.OutDate) {
		s -= 2000
	}
	return s
}

func speciesDuration(c *candidate) int {
	d := c.profile.Variety.Durations
	return d.Early + d.Middle + d.Eye + d.Blue
}

func choose(cands []*candidate, tt *timetable, opt Options) *candidate {
	return chooseWith(cands, tt, opt, false)
}

// chooseWith 选出一个可行候选。打分里已计入当前时间表的拥挤度(同乡同日
// 已排的批数与叶量占用),这里只需按“硬约束优先、分数次之”的顺序挑选。
// relax 为真时(第二轮兜底)只坚持“室温度相容、室容量”两条硬约束,
// 允许同日领种超载与桑叶偏紧,以便每一批都有明确归宿。
func chooseWith(cands []*candidate, tt *timetable, opt Options, relax bool) *candidate {
	// 为每个候选计算考虑拥挤后的最终分。
	for _, c := range cands {
		c.score += congestionPenalty(c, tt, opt)
		c.score += roomPackingBonus(c, tt)
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	if !relax {
		// 第一遍:硬约束 + 领种能力都满足者中择优。
		for _, c := range cands {
			if ok, _ := tt.compatible(c, opt); ok && tt.hatchFits(c, opt) {
				return c
			}
		}
		// 第二遍:仅硬约束满足,领种能力可超(由改派/告警处理)。
		for _, c := range cands {
			if ok, _ := tt.compatible(c, opt); ok {
				return c
			}
		}
		return nil
	}
	for _, c := range cands {
		if ok, _ := tt.compatible(c, opt); ok {
			return c
		}
	}
	return nil
}

// roomPackingBonus 在分数相近的候选之间,优先选择能把本批并入某个室现有
// 催青轮次的方案(同室已有批次且温度相容),其次才开启新室。这样可把
// 品种温度相近的批次串行压进同一间室,把其余室空出来给后续批次。
// 返回加成值;no-merge 时返回 0 表示该候选不并室。
func roomPackingBonus(c *candidate, tt *timetable) float64 {
	merged := 0
	for _, d := range c.sim.Days {
		if n := len(tt.roomTemp[c.room.ID][d.Day]); n > 0 {
			merged++
		}
	}
	if merged == 0 {
		return 0
	}
	// 并室日数越多,越能省下一间室。
	return 40 * float64(merged)
}

// congestionPenalty 依据当前时间表,对候选所在发蚁日的拥挤程度扣分。
// 同乡同日已排批数越多、已占叶量比例越高,扣分越重,从而把批次摊开到
// 桑叶更宽裕的日子。
func congestionPenalty(c *candidate, tt *timetable, opt Options) float64 {
	if c.plot == nil {
		return 0
	}
	day := c.sim.HatchDay
	n := tt.hatchN[c.batch.Plot][day]
	pen := 120 * float64(n)
	have := c.plot.AvailableKg(day)
	if have > 0 {
		used := tt.plotLeaf[c.batch.Plot][day]
		pen += 250 * (used + c.needKg) / have
	}
	return -pen
}

// ---------- 领种高峰改派 ----------

func relievePeaks(in *config.Input, opt Options, plots map[string]*leaf.Model, tt *timetable, placed map[string]*candidate) []string {
	var notes []string

	type peakKey struct {
		plot string
		day  model.Day
	}
	groups := map[peakKey][]string{} // key -> 批次 ID
	var keys []peakKey
	for id, c := range placed {
		k := peakKey{c.batch.Plot, c.sim.HatchDay}
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], id)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if keys[i].day.Before(keys[j].day) {
			return true
		}
		if keys[j].day.Before(keys[i].day) {
			return false
		}
		return keys[i].plot < keys[j].plot
	})

	for _, k := range keys {
		// 反复挪走保护分最低的批次,直到当日负载达标或无法再挪。
		for guard := 0; guard < len(groups[k])+2; guard++ {
			ids := liveGroup(groups[k], placed)
			count, sheets := 0, 0
			_ = count
			for _, id := range ids {
				sheets += placed[id].batch.Sheets
			}
			over := len(ids) > opt.HatchPeakBatches
			if opt.HatchCapSheets > 0 && sheets > opt.HatchCapSheets {
				over = true
			}
			if !over {
				break
			}
			// 按保护分升序,先试最低的。
			sort.SliceStable(ids, func(i, j int) bool {
				return protection(in, plots, placed[ids[i]].batch) < protection(in, plots, placed[ids[j]].batch)
			})
			moved := false
			for _, id := range ids {
				cur := placed[id]
				curDay := cur.sim.HatchDay
				alt := findRelocation(in, opt, tt, cur, placed)
				if alt == nil {
					continue
				}
				tt.remove(cur)
				tt.commit(alt)
				placed[id] = alt
				notes = append(notes, fmt.Sprintf(
					"%s:发蚁日 %s → %s(%s),为同乡同日的 %d 批领种压力让位(P%d,%s)",
					id, curDay, alt.sim.HatchDay, alt.room.ID, len(ids),
					cur.batch.Priority, cur.batch.Variety))
				moved = true
				break
			}
			if !moved {
				break
			}
		}
	}
	return notes
}

func liveGroup(ids []string, placed map[string]*candidate) []string {
	var out []string
	for _, id := range ids {
		if _, ok := placed[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// protection 决定发蚁撞车时保住哪批:值越大越该保。
func protection(in *config.Input, plots map[string]*leaf.Model, b model.Batch) float64 {
	p := float64(b.Priority) * 100
	if b.Voltism == model.Bivoltine {
		p += 150 // 关系到下一季制种
	}
	p += float64(b.Sheets) * 0.15
	if m := plots[b.Plot]; m != nil && m.Window(0.75) <= 2 {
		p += 120 // 该乡适熟叶窗口极短,错过就没叶
	}
	return p
}

// findRelocation 寻找一个能改派到的方案:换室、换入室日或换温度偏移。
func findRelocation(in *config.Input, opt Options, tt *timetable, cur *candidate, placed map[string]*candidate) *candidate {
	v := in.VarietyOf(cur.batch.Variety)
	var best *candidate
	bestScore := -1e18
	curTender, curOK := 0.0, false
	if cur.plot != nil {
		curTender, curOK = cur.plot.Tender(cur.sim.HatchDay)
	}
	for _, room := range in.Rooms {
		if room.CapacitySheets > 0 && cur.batch.Sheets > room.CapacitySheets {
			continue
		}
		for sd := 0; sd <= opt.MaxStartDelay+4; sd++ {
			start := cur.batch.OutDate.Add(sd)
			for _, bias := range opt.Biases {
				p := physio.NewProfile(v).WithBias(bias)
				sim := physio.Simulate(p, start)
				if sim.HatchDay.String() == cur.sim.HatchDay.String() && room.ID == cur.room.ID && bias == cur.profile.Bias {
					continue // 原地
				}
				if cur.batch.Voltism == model.Bivoltine && !sim.LateOK {
					continue
				}
				c := &candidate{batch: cur.batch, plot: cur.plot, room: room, start: start, profile: p, sim: sim}
				c.needKg = cur.needKg
				if c.plot != nil {
					t, ok := c.plot.Tender(sim.HatchDay)
					if !ok || t < opt.MinTender {
						continue
					}
					if c.plot.SuitableKg(sim.HatchDay, opt.MinTender) < c.needKg {
						continue
					}
					c.tender, c.hasLeaf, c.leafOK = t, true, true
				}
				tt.remove(cur)
				ok, _ := tt.compatible(c, opt)
				tt.commit(cur)
				if !ok {
					continue
				}
				sc := scoreCandidate(c, opt)
				// 改派到比自己原发蚁日更"差"的叶,应有额外扣分;但首要目标是可行。
				if sc > bestScore {
					bestScore = sc
					best = c
				}
				_ = curTender
				_ = curOK
			}
		}
	}
	if best == nil {
		return nil
	}
	best.score = bestScore
	best.tender, best.leafKg, best.hasLeaf, best.leafOK = leafInfo(best, opt)
	return best
}

// ---------- 输出 ----------

func toBatchPlan(c *candidate) model.BatchPlan {
	bp := model.BatchPlan{
		Batch: c.batch, Room: c.room.ID,
		OutDate: c.batch.OutDate, StartDay: c.start,
		EyeDay: c.sim.EyeDay, BlueEyeDay: c.sim.BlueDay, HatchDay: c.sim.HatchDay,
		LeafKg: round1(c.needKg), LeafHave: round1(c.leafKg), Tender: round2(c.tender),
		Deferred: c.start.Diff(c.batch.OutDate),
	}
	for _, d := range c.sim.Days {
		bp.Days = append(bp.Days, model.PlanDay{
			Day: d.Day, Room: c.room.ID, Batches: []string{c.batch.ID},
			Stage: d.Stage, StageName: d.Stage.String(),
			Temp: round1(d.Params.Temp), Humidity: round1(d.Params.Hum),
			LightHours: round1(d.Params.Light), LightLux: d.Params.Lux,
		})
	}
	if c.batch.Voltism == model.Bivoltine && !c.sim.LateOK {
		bp.Warnings = append(bp.Warnings, "二化性后期温光不足,有产不越年卵风险: "+c.sim.LateDetail)
	}
	if !c.hasLeaf {
		bp.Warnings = append(bp.Warnings, "发蚁日无桑叶测报,需现场核实")
	} else if !c.leafOK {
		if c.tender < 0.01 {
			bp.Warnings = append(bp.Warnings, "发蚁日桑叶测报缺失或不可用,需现场核实")
		} else if c.tender >= 0.75 && c.leafKg >= c.needKg {
			// 不应发生:leafOK 已涵盖两种情况;保险处理。
			bp.Warnings = append(bp.Warnings, fmt.Sprintf("发蚁日桑叶情况异常:需 %.1fkg,可用 %.1fkg,嫩度 %.2f", c.needKg, c.leafKg, c.tender))
		} else {
			reasons := ""
			if c.tender < 0.75 {
				reasons += fmt.Sprintf("嫩度仅 %.2f(低于适熟下限)", c.tender)
			}
			if c.leafKg < c.needKg {
				if reasons != "" {
					reasons += ","
				}
				reasons += fmt.Sprintf("可采 %.1fkg 不足需 %.1fkg", c.leafKg, c.needKg)
			}
			if reasons == "" {
				reasons = fmt.Sprintf("嫩度 %.2f、可采 %.1fkg、需 %.1fkg", c.tender, c.leafKg, c.needKg)
			}
			bp.Warnings = append(bp.Warnings, "发蚁日桑叶不适:"+reasons+";应及时与乡里协商调叶或抢在叶最嫩时发蚁")
		}
	}
	return bp
}

func buildRoomDaily(plans []model.BatchPlan, in *config.Input, tt *timetable) []model.RoomDaily {
	type key struct {
		room string
		day  model.Day
	}
	type agg struct {
		day   model.PlanDay
		stage model.Stage
	}
	merged := map[key]*agg{}
	var order []key
	for _, bp := range plans {
		for _, d := range bp.Days {
			k := key{bp.Room, d.Day}
			if a, ok := merged[k]; ok {
				a.day.Batches = append(a.day.Batches, d.Batches...)
				if d.Temp > a.day.Temp {
					a.day.Temp = d.Temp
				}
				if d.Humidity > a.day.Humidity {
					a.day.Humidity = d.Humidity
				}
				if d.LightHours > a.day.LightHours {
					a.day.LightHours = d.LightHours
				}
				if d.Stage > a.stage {
					a.stage = d.Stage
					a.day.Stage = d.Stage
					a.day.StageName = d.StageName
				}
				continue
			}
			cp := d
			cp.Batches = append([]string(nil), d.Batches...)
			merged[k] = &agg{day: cp, stage: d.Stage}
			order = append(order, k)
		}
	}
	byRoom := map[string][]key{}
	var rooms []string
	for _, k := range order {
		if _, ok := byRoom[k.room]; !ok {
			rooms = append(rooms, k.room)
		}
		byRoom[k.room] = append(byRoom[k.room], k)
	}
	sort.Slice(rooms, func(i, j int) bool { return rooms[i] < rooms[j] })
	var out []model.RoomDaily
	for _, rid := range rooms {
		ks := byRoom[rid]
		sort.Slice(ks, func(i, j int) bool { return ks[i].day.Before(ks[j].day) })
		rd := model.RoomDaily{Room: rid}
		for _, r := range in.Rooms {
			if r.ID == rid {
				rd.Name = r.Name
			}
		}
		for _, k := range ks {
			rd.Days = append(rd.Days, merged[k].day)
			if e := tt.roomSheets[rid][k.day]; e > rd.PeakSheets {
				rd.PeakSheets = e
			}
		}
		out = append(out, rd)
	}
	return out
}

func inspect(plans []model.BatchPlan, tt *timetable, opt Options) []model.Conflict {
	var out []model.Conflict
	// 仍超领种能力的(乡,日)
	for plot, days := range tt.hatchN {
		for day, n := range days {
			if n <= opt.HatchPeakBatches {
				continue
			}
			var ids []string
			var sheets int
			for _, p := range plans {
				if p.Batch.Plot == plot && p.HatchDay.String() == day.String() {
					ids = append(ids, p.Batch.ID)
					sheets += p.Batch.Sheets
				}
			}
			out = append(out, model.Conflict{
				Day: day, Kind: "hatch-peak", Severity: "hard", BatchIDs: ids,
				Detail: fmt.Sprintf("乡 %s 当日 %d 批(%d 张)发蚁,超过领种能力 %d 批且已无法改派", plot, n, sheets, opt.HatchPeakBatches),
			})
		}
	}
	for _, p := range plans {
		if p.Batch.Voltism == model.Bivoltine && hasWarning(p, "产不越年卵") {
			out = append(out, model.Conflict{
				Day: p.BlueEyeDay, Kind: "voltism", Severity: "hard", BatchIDs: []string{p.Batch.ID},
				Detail: fmt.Sprintf("批次 %s 二化性后期温光不足,有产不越年卵风险", p.Batch.ID),
			})
		}
		if p.LeafHave+0.001 < p.LeafKg {
			out = append(out, model.Conflict{
				Day: p.HatchDay, Kind: "leaf", Severity: "warn", BatchIDs: []string{p.Batch.ID},
				Detail: fmt.Sprintf("批次 %s 发蚁日适熟叶 %.1fkg < 需 %.1fkg", p.Batch.ID, p.LeafHave, p.LeafKg),
			})
		}
		// 入室推迟过久:提醒桑叶已老、催青期被压缩的风险。
		if p.Deferred > opt.MaxStartDelay {
			out = append(out, model.Conflict{
				Day: p.StartDay, Kind: "capacity", Severity: "warn", BatchIDs: []string{p.Batch.ID},
				Detail: fmt.Sprintf("批次 %s 因催青室排不下,入室推迟到出库后第 %d 天(%s),已超过常规窗口 %d 天;建议增开催青室或与种场协商调整出库日",
					p.Batch.ID, p.Deferred, p.StartDay, opt.MaxStartDelay),
			})
		}
		if p.Tender > 0 && p.Tender < opt.MinTender {
			out = append(out, model.Conflict{
				Day: p.HatchDay, Kind: "leaf", Severity: "warn", BatchIDs: []string{p.Batch.ID},
				Detail: fmt.Sprintf("批次 %s 发蚁日桑叶嫩度 %.2f 低于适熟下限 %.2f", p.Batch.ID, p.Tender, opt.MinTender),
			})
		}
	}
	return out
}

func hasWarning(p model.BatchPlan, sub string) bool {
	for _, w := range p.Warnings {
		if stringContains(w, sub) {
			return true
		}
	}
	return false
}

// ---------- 小工具 ----------

func incI(m map[string]map[model.Day]int, a string, d model.Day, v int) {
	if m[a] == nil {
		m[a] = map[model.Day]int{}
	}
	m[a][d] += v
}
func decI(m map[string]map[model.Day]int, a string, d model.Day, v int) {
	if m[a] != nil {
		m[a][d] -= v
	}
}
func incF(m map[string]map[model.Day][]float64, a string, d model.Day, v float64) {
	if m[a] == nil {
		m[a] = map[model.Day][]float64{}
	}
	m[a][d] = append(m[a][d], v)
}
func decF(m map[string]map[model.Day][]float64, a string, d model.Day, v float64) {
	if m[a] == nil {
		return
	}
	s := m[a][d]
	for i := range s {
		if abs(s[i]-v) < 0.01 {
			m[a][d] = append(s[:i], s[i+1:]...)
			return
		}
	}
}
func incF2(m map[string]map[model.Day]float64, a string, d model.Day, v float64) {
	if m[a] == nil {
		m[a] = map[model.Day]float64{}
	}
	m[a][d] += v
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
func round1(x float64) float64 { return float64(int(x*10+0.5)) / 10 }
func round2(x float64) float64 { return float64(int(x*100+0.5)) / 100 }

func stringContains(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
