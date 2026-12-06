// Package leaf 根据各乡桑园的逐日嫩度记录,推算每天可提供的适熟叶量,
// 以及哪些日子适合发蚁(叶够嫩、量够)。
package leaf

import (
	"sort"

	"example.com/cuiqing/internal/model"
)

// Model 是单个乡桑园的桑叶曲线。嫩度在相邻测报日之间线性插值。
type Model struct {
	Plot model.Plot
	days []model.Day
	tend []float64
}

// New 构建插值模型。样本按日期排序。
func New(p model.Plot) *Model {
	m := &Model{Plot: p}
	type kv struct {
		d model.Day
		v float64
	}
	var s []kv
	for _, x := range p.Samples {
		s = append(s, kv{x.Day, x.Tender})
	}
	sort.Slice(s, func(i, j int) bool { return s[i].d.Before(s[j].d) })
	m.days = make([]model.Day, len(s))
	m.tend = make([]float64, len(s))
	for i, x := range s {
		m.days[i] = x.d
		m.tend[i] = x.v
	}
	return m
}

// Tender 返回某日桑叶嫩度;落在测报范围外时 ok=false。
func (m *Model) Tender(d model.Day) (float64, bool) {
	n := len(m.days)
	if n == 0 {
		return 0, false
	}
	if !d.Before(m.days[0]) && d.String() == m.days[0].String() {
		return m.tend[0], true
	}
	if d.Before(m.days[0]) || m.days[n-1].Before(d) {
		return 0, false
	}
	i := sort.Search(n, func(i int) bool { return !m.days[i].Before(d) })
	if i < n && m.days[i].String() == d.String() {
		return m.tend[i], true
	}
	// 在 m.days[i-1] 与 m.days[i] 之间插值。
	a, b := m.days[i-1], m.days[i]
	span := float64(b.Diff(a))
	off := float64(d.Diff(a))
	frac := off / span
	return m.tend[i-1] + (m.tend[i]-m.tend[i-1])*frac, true
}

// AvailableKg 返回某日可用于发蚁的嫩叶量(公斤),按嫩度折算:
// 嫩度越高,可采的适熟叶比例越大。嫩度取平方,使老叶的可用量迅速下降。
// 即使嫩度低于发蚁下限,也返回真实可采量(而不是 0),便于现场判断缺多少叶;
// 是否“够嫩”由调用方用 Tender 与下限比较。
func (m *Model) AvailableKg(d model.Day) float64 {
	t, ok := m.Tender(d)
	if !ok {
		return 0
	}
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return m.Plot.PeakLeafKg * t * t
}

// SuitableKg 返回某日嫩度达标时的可采叶量;未达标返回 0。
func (m *Model) SuitableKg(d model.Day, minTender float64) float64 {
	if t, ok := m.Tender(d); !ok || t < minTender {
		return 0
	}
	return m.AvailableKg(d)
}

// TenderDays 返回嫩度 >= minTender 的所有测报日,按日期升序。
// 仅含相邻测报日;若样本间隔超过 7 天则中间日的嫩度已由插值给出,
// 但这里保守地只列出有实测记录的日子,避免把未测报的日子当作可靠依据。
func (m *Model) TenderDays(minTender float64) []model.Day {
	var out []model.Day
	for i, d := range m.days {
		if m.tend[i] >= minTender {
			out = append(out, d)
		}
	}
	return out
}

// BestDay 返回嫩度最高的测报日。
func (m *Model) BestDay() (model.Day, float64) {
	best := -1
	for i := range m.tend {
		if best < 0 || m.tend[i] > m.tend[best] {
			best = i
		}
	}
	if best < 0 {
		return model.Day{}, 0
	}
	return m.days[best], m.tend[best]
}

// Window 返回连续适熟(>=minTender)的日数,用于判断该乡“抢发蚁”的紧迫程度。
func (m *Model) Window(minTender float64) int {
	return len(m.TenderDays(minTender))
}
