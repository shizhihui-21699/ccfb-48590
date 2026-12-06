// Command cuiqing 是催青排程的命令行入口。
//
//	cuiqing -in testdata/input.json                 # 文本排程
//	cuiqing -in testdata/input.json -format json    # JSON
//	cuiqing -in testdata/input.json -format md -out plan.md
//	cuiqing -serve :8080 -in testdata/input.json    # 常驻服务
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"example.com/cuiqing/internal/config"
	"example.com/cuiqing/internal/planner"
	"example.com/cuiqing/internal/report"
	"example.com/cuiqing/internal/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		inPath    = flag.String("in", "", "输入 JSON 路径")
		format    = flag.String("format", "text", "输出格式: text | json | md")
		outPath   = flag.String("out", "", "输出文件,留空打印到标准输出")
		serve     = flag.String("serve", "", "以 HTTP 服务方式运行,如 :8080")
		peak      = flag.Int("peak", 3, "每乡每日最多发蚁批数")
		capSheets = flag.Int("cap-sheets", 0, "每乡每日最多发蚁张数,0=不限")
		minTender = flag.Float64("min-tender", 0.75, "发蚁日桑叶嫩度下限")
		maxDelay  = flag.Int("max-delay", 6, "相对出库日最多推迟入室天数")
	)
	flag.Parse()

	if *serve != "" {
		if *inPath == "" {
			return fmt.Errorf("-serve 需要 -in 提供输入")
		}
		addr := *serve
		if addr == "true" || addr == "1" {
			addr = ":8080"
		}
		return server.ListenAndServe(addr, *inPath)
	}

	if *inPath == "" {
		flag.Usage()
		return fmt.Errorf("必须提供 -in")
	}
	input, err := config.Load(*inPath)
	if err != nil {
		return err
	}
	opt := planner.DefaultOptions()
	opt.HatchPeakBatches = *peak
	opt.HatchCapSheets = *capSheets
	opt.MinTender = *minTender
	opt.MaxStartDelay = *maxDelay

	sched, err := planner.Plan(input, opt)
	if err != nil {
		return err
	}
	sched.GeneratedAt = time.Now()

	var out string
	switch *format {
	case "json":
		b, err := json.MarshalIndent(sched, "", "  ")
		if err != nil {
			return err
		}
		out = string(b) + "\n"
	case "md":
		out = report.Markdown(sched)
	case "text":
		out = report.Text(sched)
	default:
		return fmt.Errorf("未知输出格式 %q", *format)
	}
	if *outPath != "" {
		return os.WriteFile(*outPath, []byte(out), 0o644)
	}
	fmt.Print(out)
	return nil
}
