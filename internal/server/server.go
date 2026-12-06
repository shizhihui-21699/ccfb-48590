// Package server 提供一个 HTTP 排程服务:
//
//	GET  /health
//	POST /plan   提交完整输入 JSON,返回排程 JSON
//	GET  /plan   (若启动时带 -in)用启动时的输入重新排程
//	GET  /report (若启动时带 -in)返回文本排程
package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"example.com/cuiqing/internal/config"
	"example.com/cuiqing/internal/planner"
	"example.com/cuiqing/internal/report"
)

// Handler 返回一个排程 HTTP 路由。
// 若 base 非空,GET /plan 与 GET /report 使用它作为默认输入。
func Handler(base *config.Input) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/plan", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var in config.Input
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
			if err := dec.Decode(&in); err != nil {
				writeErr(w, http.StatusBadRequest, "输入 JSON 解析失败: "+err.Error())
				return
			}
			if err := in.Prepare(); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			servePlan(w, &in)
		case http.MethodGet:
			if base == nil {
				writeErr(w, http.StatusBadRequest, "请改用 POST /plan 提交输入")
				return
			}
			servePlan(w, base)
		default:
			w.Header().Set("Allow", "GET, POST")
			writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET/POST")
		}
	})
	mux.HandleFunc("/report", func(w http.ResponseWriter, r *http.Request) {
		if base == nil {
			writeErr(w, http.StatusBadRequest, "启动时未提供 -in,无法生成报告")
			return
		}
		sched, err := planner.Plan(base, planner.DefaultOptions())
		if err != nil {
			writeErr(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		sched.GeneratedAt = time.Now()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(report.Text(sched)))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "催青排程服务\n  GET  /health\n  POST /plan (JSON 输入)\n  GET  /plan (默认输入)\n  GET  /report")
	})
	return mux
}

func servePlan(w http.ResponseWriter, in *config.Input) {
	sched, err := planner.Plan(in, planner.DefaultOptions())
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	sched.GeneratedAt = time.Now()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(sched)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// ListenAndServe 启动 HTTP 服务。
func ListenAndServe(addr, inPath string) error {
	var base *config.Input
	if inPath != "" {
		var err error
		base, err = config.Load(inPath)
		if err != nil {
			return err
		}
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           Handler(base),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("催青排程服务监听 %s", addr)
	return srv.ListenAndServe()
}
