// Package report 把排程结果渲染成便于张贴、口头布置的文本。
package report

import (
	"fmt"
	"sort"
	"strings"

	"example.com/cuiqing/internal/model"
)

// Text 渲染整个排程。
func Text(s *model.Schedule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "催青排程  %s ~ %s  生成于 %s\n", s.HorizonFrom, s.HorizonTo, s.GeneratedAt.Format("2006-01-02 15:04"))
	b.WriteString(strings.Repeat("=", 72))
	b.WriteString("\n\n")

	b.WriteString("一、各批发蚁安排\n")
	b.WriteString(fmt.Sprintf("%-10s %-8s %4s %8s %6s %8s %8s %8s %-6s %6s %6s %s\n",
		"批次", "品种", "张", "出库", "室", "入室", "点青", "转青", "发蚁日", "需叶kg", "有叶kg", "嫩度"))
	for _, p := range s.Batches {
		fmt.Fprintf(&b, "%-10s %-8s %4d %8s %6s %8s %8s %8s %-6s %6.1f %6.1f %6.2f\n",
			p.Batch.ID, p.Batch.Variety, p.Batch.Sheets, p.OutDate, p.Room, p.StartDay,
			p.EyeDay.MonthDay(), p.BlueEyeDay.MonthDay(), p.HatchDay.MonthDay(),
			p.LeafKg, p.LeafHave, p.Tender)
	}
	b.WriteString("\n")

	for _, p := range s.Batches {
		if p.Adjust != "" || len(p.Warnings) > 0 {
			fmt.Fprintf(&b, "  · %s", p.Batch.ID)
			if p.Adjust != "" {
				fmt.Fprintf(&b, ": %s", p.Adjust)
			}
			for _, w := range p.Warnings {
				fmt.Fprintf(&b, "\n      ! %s", w)
			}
			b.WriteString("\n")
		}
	}
	if len(s.Batches) > 0 {
		b.WriteString("\n")
	}

	b.WriteString("二、各室逐日温湿光\n")
	for _, rd := range s.Rooms {
		name := rd.Room
		if rd.Name != "" {
			name = rd.Room + "(" + rd.Name + ")"
		}
		fmt.Fprintf(&b, "\n[%s] 峰值 %d 张\n", name, rd.PeakSheets)
		b.WriteString(fmt.Sprintf("  %-6s %-10s %-8s %-6s %-6s %-6s %-6s %s\n",
			"日期", "批次", "阶段", "温度", "湿度", "光照h", "照度", "备注"))
		for _, d := range rd.Days {
			fmt.Fprintf(&b, "  %-6s %-10s %-8s %5.1f℃ %5.1f%% %6.1f %6d %s\n",
				d.Day.MonthDay(), strings.Join(d.Batches, ","), d.StageName,
				d.Temp, d.Humidity, d.LightHours, d.LightLux, d.Note)
		}
	}

	if len(s.Conflicts) > 0 {
		b.WriteString("\n三、风险与冲突\n")
		cs := append([]model.Conflict(nil), s.Conflicts...)
		sort.SliceStable(cs, func(i, j int) bool {
			if cs[i].Severity != cs[j].Severity {
				return cs[i].Severity == "hard"
			}
			return cs[i].Day.Before(cs[j].Day)
		})
		for _, c := range cs {
			tag := "风险"
			if c.Severity == "hard" {
				tag = "严重"
			}
			fmt.Fprintf(&b, "  [%s] %s %s\n", tag, c.Day, c.Detail)
		}
	}

	if len(s.Notes) > 0 {
		b.WriteString("\n四、为领种高峰所做的调整\n")
		for _, n := range s.Notes {
			fmt.Fprintf(&b, "  · %s\n", n)
		}
	}
	return b.String()
}

// Markdown 输出便于存档或贴进文档。
func Markdown(s *model.Schedule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 催青排程 %s ~ %s\n\n", s.HorizonFrom, s.HorizonTo)
	b.WriteString("## 各批发蚁日\n\n")
	b.WriteString("| 批次 | 品种 | 张 | 出库 | 室 | 入室 | 点青 | 转青 | 发蚁 | 需叶kg | 有叶kg | 嫩度 |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, p := range s.Batches {
		fmt.Fprintf(&b, "| %s | %s | %d | %s | %s | %s | %s | %s | %s | %.1f | %.1f | %.2f |\n",
			p.Batch.ID, p.Batch.Variety, p.Batch.Sheets, p.OutDate, p.Room, p.StartDay,
			p.EyeDay, p.BlueEyeDay, p.HatchDay, p.LeafKg, p.LeafHave, p.Tender)
	}
	b.WriteString("\n## 各室逐日\n\n")
	for _, rd := range s.Rooms {
		fmt.Fprintf(&b, "### %s(峰值 %d 张)\n\n", rd.Room, rd.PeakSheets)
		b.WriteString("| 日期 | 批次 | 阶段 | 温度℃ | 湿度% | 光照h | 照度lux |\n|---|---|---|---|---|---|---|\n")
		for _, d := range rd.Days {
			fmt.Fprintf(&b, "| %s | %s | %s | %.1f | %.1f | %.1f | %d |\n",
				d.Day.MonthDay(), strings.Join(d.Batches, ","), d.StageName, d.Temp, d.Humidity, d.LightHours, d.LightLux)
		}
		b.WriteString("\n")
	}
	if len(s.Conflicts) > 0 {
		b.WriteString("## 风险与冲突\n\n")
		for _, c := range s.Conflicts {
			fmt.Fprintf(&b, "- **[%s]** %s %s\n", c.Severity, c.Day, c.Detail)
		}
		b.WriteString("\n")
	}
	if len(s.Notes) > 0 {
		b.WriteString("## 领种高峰调整\n\n")
		for _, n := range s.Notes {
			fmt.Fprintf(&b, "- %s\n", n)
		}
	}
	return b.String()
}
