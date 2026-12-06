// Package model 定义催青排程的领域模型:品种、批次、催青室、乡桑园、
// 每日温湿光安排以及排程结果。
package model

import "time"

// Voltism 是蚕种的化性。
type Voltism int

const (
	// Bivoltine 二化性:催青后期若温度偏低、光照不足,会产不越年卵,
	// 下一季无种可继,必须严格保证后期温光。
	Bivoltine Voltism = iota
	// Univoltine 一化性:只有越年卵,后期温光要求宽松,但仍需达到转青。
	Univoltine
)

func (v Voltism) String() string {
	if v == Bivoltine {
		return "二化"
	}
	return "一化"
}

// ParseVoltism 解析 "二化"/"bivoltine"/"bi" 等写法。
func ParseVoltism(s string) (Voltism, bool) {
	switch s {
	case "二化", "二化性", "bivoltine", "bi", "bv", "2":
		return Bivoltine, true
	case "一化", "一化性", "univoltine", "uni", "uv", "1":
		return Univoltine, true
	}
	return Bivoltine, false
}

// Batch 是一批蚕种(通常为同一品种、同一母蛾批次)。数量以“张”计,
// 一张标准种约 2.5 万粒卵。
type Batch struct {
	ID          string  `json:"id"`
	Variety     string  `json:"variety"`
	Voltism     Voltism `json:"-"`                 // 由品种目录解析
	VoltismCode string  `json:"voltism,omitempty"` // 可显式覆盖品种目录
	Sheets      int     `json:"sheets"`            // 张数
	OutDate     Day     `json:"outdate"`           // 出库日期
	Plot        string  `json:"plot"`              // 主要服务的乡/桑园
	Priority    int     `json:"priority"`          // 领种优先级,越大越优先(种场指令)
	Note        string  `json:"note,omitempty"`

	LeafKgPerSheet float64 `json:"-"` // 由品种目录解析;发蚁当日每张需嫩叶(公斤)
}

// Day 是以“日”为单位、无时区的日期,内部存 time.Time 的零点。
type Day struct{ T time.Time }

func NewDay(y int, m time.Month, d int) Day {
	return Day{T: time.Date(y, m, d, 0, 0, 0, 0, time.UTC)}
}

func DayFromTime(t time.Time) Day {
	y, m, d := t.Date()
	return Day{T: time.Date(y, m, d, 0, 0, 0, 0, time.UTC)}
}

// ParseDay 接受 "YYYY-MM-DD"。
func ParseDay(s string) (Day, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return Day{}, err
	}
	return DayFromTime(t), nil
}

func (d Day) String() string    { return d.T.Format("2006-01-02") }
func (d Day) MonthDay() string  { return d.T.Format("01-02") }
func (d Day) Add(n int) Day     { return Day{T: d.T.AddDate(0, 0, n)} }
func (d Day) Before(o Day) bool { return d.T.Before(o.T) }
func (d Day) Diff(o Day) int    { return int(d.T.Sub(o.T).Hours() / 24) }

func (d Day) MarshalJSON() ([]byte, error) {
	return []byte(`"` + d.String() + `"`), nil
}

func (d *Day) UnmarshalJSON(b []byte) error {
	s := string(b)
	if len(s) < 2 || s[0] != '"' {
		return nil
	}
	parsed, err := ParseDay(s[1 : len(s)-1])
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// Room 是一间催青室。
type Room struct {
	ID             string  `json:"id"`
	Name           string  `json:"name,omitempty"`
	CapacitySheets int     `json:"capacity_sheets"`      // 可容纳张数
	LeadHours      float64 `json:"lead_hours,omitempty"` // 启动至稳定控温所需预热(小时)
	ResetDays      int     `json:"reset_days,omitempty"` // 清室消毒所需天数
}

// Plot 是一个乡的桑园。Samples 按日记录桑叶嫩度(0=枯老,1=最适嫩),
// 由测报点实测或田间查定给出;PeakLeafKg 为嫩度最佳日该乡可采嫩叶量。
type Plot struct {
	ID               string       `json:"id"`
	Name             string       `json:"name,omitempty"`
	PeakLeafKg       float64      `json:"peak_leaf_kg"`       // 适熟嫩叶盛期日可采量(公斤)
	ReceiveCapSheets int          `json:"receive_cap_sheets"` // 每日可领种张数,0=不限
	Samples          []LeafSample `json:"leaf_samples"`
}

// LeafSample 是某乡某日的桑叶嫩度。
type LeafSample struct {
	Day    Day     `json:"day"`
	Tender float64 `json:"tender"` // 0..1,越大越适嫩
}

// 催青胚子发育阶段。
type Stage int

const (
	StagePre    Stage = iota // 出库前
	StageEarly               // 前期(至头身)
	StageMiddle              // 中期
	StageEye                 // 点青期(至转青)
	StageBlue                // 转青期(至发蚁)
	StageHatch               // 发蚁
	StageDone                // 结束
)

var stageNames = map[Stage]string{
	StagePre:    "备催",
	StageEarly:  "前期",
	StageMiddle: "中期",
	StageEye:    "点青期",
	StageBlue:   "转青期",
	StageHatch:  "发蚁",
	StageDone:   "结束",
}

func (s Stage) String() string { return stageNames[s] }

// PlanDay 记录一间室在某天的安排。一间室当日只有一个温度设定,
// 共用该室的批次共享 Temp/Humidity/LightHours。
type PlanDay struct {
	Day        Day      `json:"day"`
	Room       string   `json:"room"`
	Batches    []string `json:"batches"`
	Stage      Stage    `json:"-"`
	StageName  string   `json:"stage"`
	Temp       float64  `json:"temp_c"`
	Humidity   float64  `json:"humidity_pct"`
	LightHours float64  `json:"light_hours"`
	LightLux   int      `json:"light_lux"`
	Note       string   `json:"note,omitempty"`
}

// BatchPlan 是一批蚕种的完整排程。
type BatchPlan struct {
	Batch      Batch     `json:"batch"`
	Room       string    `json:"room"`
	OutDate    Day       `json:"outdate"`
	StartDay   Day       `json:"start_day"`
	EyeDay     Day       `json:"eye_day"`      // 点青日
	BlueEyeDay Day       `json:"blue_eye_day"` // 转青日
	HatchDay   Day       `json:"hatch_day"`    // 发蚁日
	LeafKg     float64   `json:"leaf_kg"`      // 发蚁当日需嫩叶
	LeafHave   float64   `json:"leaf_available_kg"`
	Tender     float64   `json:"leaf_tender"`
	Days       []PlanDay `json:"days"`
	Warnings   []string  `json:"warnings,omitempty"`
	Deferred   int       `json:"deferred_days,omitempty"` // 相对出库日推迟入室几天
	Adjust     string    `json:"adjust,omitempty"`        // 因领种高峰改派的说明
}

// RoomDaily 汇总一间室逐日安排,供打印张贴。
type RoomDaily struct {
	Room       string    `json:"room"`
	Name       string    `json:"name,omitempty"`
	Days       []PlanDay `json:"days"`
	PeakSheets int       `json:"peak_sheets"`
}

// Conflict 记录未完全满足的约束。
type Conflict struct {
	Day      Day      `json:"day"`
	Room     string   `json:"room,omitempty"`
	BatchIDs []string `json:"batches,omitempty"`
	Kind     string   `json:"kind"`     // leaf | hatch-peak | capacity | voltism | outdate
	Severity string   `json:"severity"` // warn | hard
	Detail   string   `json:"detail"`
}

// Schedule 是排程服务的输出。
type Schedule struct {
	GeneratedAt time.Time   `json:"generated_at"`
	HorizonFrom Day         `json:"horizon_from"`
	HorizonTo   Day         `json:"horizon_to"`
	Batches     []BatchPlan `json:"batches"`
	Rooms       []RoomDaily `json:"rooms"`
	Conflicts   []Conflict  `json:"conflicts,omitempty"`
	Notes       []string    `json:"notes,omitempty"`
}
