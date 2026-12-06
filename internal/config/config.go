// Package config 负责从 JSON 载入排程输入:品种目录、催青室、乡桑园、批次清单。
package config

import (
	"encoding/json"
	"fmt"
	"os"

	"example.com/cuiqing/internal/model"
)

// Variety 是品种目录条目:化性及生理参数。
type Variety struct {
	Name           string        `json:"name"`
	Voltism        model.Voltism `json:"-"`
	VoltismCode    string        `json:"voltism"`
	LeafKgPerSheet float64       `json:"leaf_kg_per_sheet"` // 发蚁当日每张需嫩叶(公斤)

	// Temps 为各阶段基准温度。二化性后期(点青→转青)须 ≥ 24℃ 且光照 ≥ 16h。
	Temps PhaseTemps `json:"temps"`
	// Durations 是在基准温度下各阶段的天数。
	Durations Durations `json:"durations"`
}

type PhaseTemps struct {
	Early  float64 `json:"early"`  // 前期
	Middle float64 `json:"middle"` // 中期
	Eye    float64 `json:"eye"`    // 点青期
	Blue   float64 `json:"blue"`   // 转青期
}

type Durations struct {
	Early  int `json:"early"`
	Middle int `json:"middle"`
	Eye    int `json:"eye"`
	Blue   int `json:"blue"`
}

// Input 是完整输入。
type Input struct {
	Name      string        `json:"name"`
	Varieties []Variety     `json:"varieties"`
	Rooms     []model.Room  `json:"rooms"`
	Plots     []model.Plot  `json:"plots"`
	Batches   []model.Batch `json:"batches"`
}

// Load 从文件读入并补全解析字段。
func Load(path string) (*Input, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var in Input
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", path, err)
	}
	return &in, in.Prepare()
}

// Prepare 校验并补全派生字段。
func (in *Input) Prepare() error {
	if len(in.Rooms) == 0 {
		return fmt.Errorf("未配置催青室")
	}
	if len(in.Batches) == 0 {
		return fmt.Errorf("未配置蚕种批次")
	}
	variety := map[string]Variety{}
	for i := range in.Varieties {
		v := &in.Varieties[i]
		if v.Name == "" {
			return fmt.Errorf("品种缺少名称")
		}
		code, ok := model.ParseVoltism(v.VoltismCode)
		if !ok {
			return fmt.Errorf("品种 %s 的化性 %q 无法识别", v.Name, v.VoltismCode)
		}
		v.Voltism = code
		if v.LeafKgPerSheet == 0 {
			v.LeafKgPerSheet = 0.35
		}
		variety[v.Name] = *v
	}
	for i := range in.Batches {
		b := &in.Batches[i]
		if b.ID == "" {
			return fmt.Errorf("第 %d 批缺少 id", i+1)
		}
		v, ok := variety[b.Variety]
		if !ok {
			return fmt.Errorf("批次 %s 的品种 %q 不在品种目录中", b.ID, b.Variety)
		}
		if b.VoltismCode != "" {
			if code, ok := model.ParseVoltism(b.VoltismCode); ok {
				b.Voltism = code
			} else {
				return fmt.Errorf("批次 %s 的化性 %q 无法识别", b.ID, b.VoltismCode)
			}
		} else {
			b.Voltism = v.Voltism
		}
		if b.Sheets <= 0 {
			return fmt.Errorf("批次 %s 的张数必须为正", b.ID)
		}
		b.LeafKgPerSheet = v.LeafKgPerSheet
	}
	return nil
}

// VarietyOf 返回品种定义。
func (in *Input) VarietyOf(name string) Variety {
	for _, v := range in.Varieties {
		if v.Name == name {
			return v
		}
	}
	return Variety{Name: name, LeafKgPerSheet: 0.35}
}
