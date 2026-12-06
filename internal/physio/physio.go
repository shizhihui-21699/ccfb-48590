// Package physio 模拟蚕卵胚子的发育进程。
//
// 核心思想是“有效积温”:胚子只在高于发育起点温度(10℃)时积累发育量,
// 每个阶段需要固定的有效积温(℃·日)。前期温度高,点青、转青、发蚁
// 都提前;前期温度低则整体后移——这就是排程里“时间点随温度漂移”的来源。
//
// 二化性品种在点青至转青阶段若温度低于 24℃ 或每日光照不足 16 小时,
// 会滞育(产不越年卵),因此后期温度与光照被单独标记为硬约束。
package physio

import (
	"fmt"

	"example.com/cuiqing/internal/config"
	"example.com/cuiqing/internal/model"
)

const (
	// BaseTempZero 是发育起点温度(℃)。
	BaseTempZero = 10.0
	// DefaultLightHours 是催青期补光时长。
	DefaultLightHours = 16.5
	// DefaultLightLux 是补光强度。
	DefaultLightLux = 2500

	// BivoltineMinLateTemp 二化性点青/转青期最低温度。
	BivoltineMinLateTemp = 24.0
	// BivoltineMinLateLight 二化性点青/转青期最短光照。
	BivoltineMinLateLight = 16.0
)

// 各阶段湿度。
var stageHumidity = map[model.Stage]float64{
	model.StageEarly:  80,
	model.StageMiddle: 85,
	model.StageEye:    85,
	model.StageBlue:   80,
	model.StageHatch:  80,
}

// Profile 是一套催青温度方案。Bias 只作用于前期与中期,
// 用来在不破坏二化性后期温光要求的前提下微调发蚁日。
type Profile struct {
	Variety  config.Variety
	Bias     float64 // 前期/中期温度偏移,℃
	Light    float64 // 每日光照小时
	LightLux int
}

// NewProfile 依据品种目录生成基准方案。
func NewProfile(v config.Variety) Profile {
	return Profile{Variety: v, Light: DefaultLightHours, LightLux: DefaultLightLux}
}

// WithBias 返回调整前期温度后的副本。
func (p Profile) WithBias(b float64) Profile {
	p.Bias = b
	return p
}

func (p Profile) tempFor(st model.Stage) float64 {
	t := p.Variety.Temps
	switch st {
	case model.StageEarly:
		return clamp(t.Early+p.Bias, 21, 27.5)
	case model.StageMiddle:
		return clamp(t.Middle+p.Bias, 22, 27.5)
	case model.StageEye, model.StageBlue:
		v := t.Eye
		if st == model.StageBlue {
			v = t.Blue
		}
		// 二化性后期温度不得低于 24℃,否则改为产不越年卵。
		if p.Variety.Voltism == model.Bivoltine && v < BivoltineMinLateTemp {
			v = BivoltineMinLateTemp
		}
		return clamp(v, 20, 28)
	default: // 发蚁日
		return clamp(t.Blue-2, 23, 26)
	}
}

// Params 是某一天的温湿光设定。
type Params struct {
	Temp  float64
	Hum   float64
	Light float64
	Lux   int
}

// DayState 是模拟中的一天。
type DayState struct {
	Day    model.Day
	Stage  model.Stage
	Params Params
	Cum    float64 // 该日结束后的累计有效积温(℃·日)
}

// Result 是一批种的催青进程。
type Result struct {
	Start    model.Day
	Days     []DayState
	EyeDay   model.Day
	BlueDay  model.Day
	HatchDay model.Day
	LateOK   bool
	// LateDetail 描述二化性后期温光是否达标,未达标时说明原因。
	LateDetail string
}

// Requirements 计算各阶段的有效积温需求(℃·日)。
// 基准天数是在品种基准温度下测得的,需求 = (基准温度 - 起点温度)×天数。
func Requirements(v config.Variety) (early, middle, eye, blue float64) {
	z := BaseTempZero
	early = (v.Temps.Early - z) * float64(v.Durations.Early)
	middle = (v.Temps.Middle - z) * float64(v.Durations.Middle)
	eye = (v.Temps.Eye - z) * float64(v.Durations.Eye)
	blue = (v.Temps.Blue - z) * float64(v.Durations.Blue)
	return
}

func (p Profile) lightFactor(st model.Stage) float64 {
	// 光照对发育速率影响轻微,但明显影响滞育。
	// 这里让点青/转青期缺光时既减速又触发二化性风险。
	f := p.Light / DefaultLightHours
	if st == model.StageEye || st == model.StageBlue {
		if f < 0.9 {
			return 0.9
		}
		if f > 1.1 {
			return 1.1
		}
		return f
	}
	return 1.0
}

// Simulate 从 start 日入室开始,逐日推进,返回点青、转青、发蚁日。
func Simulate(p Profile, start model.Day) Result {
	r := Result{Start: start, LateOK: true}
	early, middle, eye, blue := Requirements(p.Variety)
	reqEyeStart := early + middle
	reqBlueStart := early + middle + eye
	reqTotal := reqBlueStart + blue

	cum := 0.0
	day := start
	eyeFound, blueFound := false, false
	for guard := 0; guard < 60; guard++ {
		stage := stageAt(cum, early, reqEyeStart, reqBlueStart, reqTotal)
		if stage == model.StageDone {
			// 今日清晨发蚁。
			params := Params{Temp: p.tempFor(model.StageHatch), Hum: stageHumidity[model.StageHatch], Light: p.Light, Lux: p.LightLux}
			r.Days = append(r.Days, DayState{Day: day, Stage: model.StageHatch, Params: params, Cum: cum})
			r.HatchDay = day
			return r
		}
		params := Params{
			Temp:  p.tempFor(stage),
			Hum:   stageHumidity[stage],
			Light: p.Light,
			Lux:   p.LightLux,
		}
		rate := (params.Temp - BaseTempZero) * p.lightFactor(stage)
		if rate < 0 {
			rate = 0
		}
		cum += rate
		r.Days = append(r.Days, DayState{Day: day, Stage: stage, Params: params, Cum: cum})

		switch stage {
		case model.StageEye:
			if !eyeFound {
				eyeFound = true
				r.EyeDay = day
			}
			if p.Variety.Voltism == model.Bivoltine && (params.Temp < BivoltineMinLateTemp || params.Light < BivoltineMinLateLight) {
				r.LateOK = false
				r.LateDetail = fmt.Sprintf("%s 点青期温度 %.1f℃、光照 %.1fh,低于二化性要求的 %.0f℃/%.0fh",
					day, params.Temp, params.Light, BivoltineMinLateTemp, BivoltineMinLateLight)
			}
		case model.StageBlue:
			if !blueFound {
				blueFound = true
				r.BlueDay = day
			}
			if p.Variety.Voltism == model.Bivoltine && (params.Temp < BivoltineMinLateTemp || params.Light < BivoltineMinLateLight) {
				r.LateOK = false
				r.LateDetail = fmt.Sprintf("%s 转青期温度 %.1f℃、光照 %.1fh,低于二化性要求的 %.0f℃/%.0fh",
					day, params.Temp, params.Light, BivoltineMinLateTemp, BivoltineMinLateLight)
			}
		}
		day = day.Add(1)
	}
	// 不应发生;保险起见按总积温估算。
	r.HatchDay = day
	return r
}

func stageAt(cum, early, reqEye, reqBlue, reqTotal float64) model.Stage {
	switch {
	case cum >= reqTotal:
		return model.StageDone
	case cum >= reqBlue:
		return model.StageBlue
	case cum >= reqEye:
		return model.StageEye
	case cum >= early:
		return model.StageMiddle
	default:
		return model.StageEarly
	}
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
