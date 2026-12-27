package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/corecraft-io/neuvoices/internal/pronounce"
	"github.com/corecraft-io/neuvoices/internal/tts"
)

// Job 是一条合成任务（批量输入的一行/一个分段）。
// 除 text/voice/language/output/seed 外，兼容旁白分段常见字段 id/seg_id、narr、speaker。
type Job struct {
	ID       string  `json:"id,omitempty"`
	SegID    string  `json:"seg_id,omitempty"`
	Text     string  `json:"text"`
	Narr     string  `json:"narr,omitempty"`
	Voice    string  `json:"voice,omitempty"`
	Speaker  string  `json:"speaker,omitempty"`
	Language string  `json:"language,omitempty"`
	Output   string  `json:"output,omitempty"`
	Seed     *uint64 `json:"seed,omitempty"`
}

// normalize 归一化兼容字段并校验文件名安全的 ID。
func (j *Job) normalize() error {
	if strings.TrimSpace(j.Text) == "" && strings.TrimSpace(j.Narr) != "" {
		j.Text = j.Narr
	}
	if j.Voice == "" {
		j.Voice = j.Speaker
	}
	if j.ID == "" {
		j.ID = j.SegID
	}
	j.ID = strings.TrimSpace(j.ID)
	if j.ID != "" {
		if j.ID == "." || j.ID == ".." || strings.ContainsAny(j.ID, `/\`) || strings.ContainsRune(j.ID, 0) {
			return fmt.Errorf("非法的分段 ID %q（不能包含路径分隔符）", j.ID)
		}
	}
	if strings.TrimSpace(j.Text) == "" {
		return fmt.Errorf("需要包含非空 text 或 narr 字段")
	}
	return nil
}

func loadJSONJobs(data []byte, name string) ([]Job, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("%s: 输入为空", name)
	}
	var jobs []Job
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &jobs); err != nil {
			return nil, fmt.Errorf("%s: JSON 解析失败: %w", name, err)
		}
	} else {
		var wrap struct {
			Segments []Job `json:"segments"`
			Items    []Job `json:"items"`
		}
		if err := json.Unmarshal(trimmed, &wrap); err != nil {
			return nil, fmt.Errorf("%s: JSON 解析失败: %w", name, err)
		}
		jobs = wrap.Segments
		if len(jobs) == 0 {
			jobs = wrap.Items
		}
	}
	if len(jobs) == 0 {
		return nil, fmt.Errorf("%s: 没有可合成的分段（segments/items 为空）", name)
	}
	for i := range jobs {
		if err := jobs[i].normalize(); err != nil {
			return nil, fmt.Errorf("%s: 第 %d 条: %w", name, i+1, err)
		}
	}
	return jobs, nil
}

func loadJobs(texts []string, input string) ([]Job, error) {
	var jobs []Job
	for _, t := range texts {
		if strings.TrimSpace(t) != "" {
			jobs = append(jobs, Job{Text: t})
		}
	}
	if input == "" {
		return jobs, nil
	}

	ext := ""
	if input != "-" {
		ext = strings.ToLower(filepath.Ext(input))
		if ext == ".json" {
			raw, err := os.ReadFile(input)
			if err != nil {
				return nil, fmt.Errorf("读取输入文件失败: %w", err)
			}
			fileJobs, err := loadJSONJobs(raw, input)
			if err != nil {
				return nil, err
			}
			return append(jobs, fileJobs...), nil
		}
	}

	var reader *bufio.Reader
	if input == "-" {
		reader = bufio.NewReader(os.Stdin)
	} else {
		f, err := os.Open(input)
		if err != nil {
			return nil, fmt.Errorf("打开输入文件失败: %w", err)
		}
		defer f.Close()
		reader = bufio.NewReader(f)
	}

	isJSONL := ext == ".jsonl"
	lineNo := 0
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			lineNo++
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				if isJSONL {
					var job Job
					if jerr := json.Unmarshal([]byte(trimmed), &job); jerr != nil {
						return nil, fmt.Errorf("%s:%d: JSON 解析失败: %w", input, lineNo, jerr)
					}
					if nerr := job.normalize(); nerr != nil {
						return nil, fmt.Errorf("%s:%d: %w", input, lineNo, nerr)
					}
					jobs = append(jobs, job)
				} else {
					jobs = append(jobs, Job{Text: trimmed})
				}
			}
		}
		if err != nil {
			break
		}
	}
	return jobs, nil
}

func runSynth(args []string) int {
	o := newOptions("synth")
	var texts stringList
	var input, voiceName, language, outDir, output string
	var stream, skipExisting bool
	o.fs.Var(&texts, "text", "待合成文本（可重复）")
	o.fs.StringVar(&input, "input", "", "批量输入：.json/.jsonl 任务对象（支持 segments/items、id/seg_id、text/narr、voice/speaker、language、output、seed），纯文本按行；- 为标准输入")
	o.fs.StringVar(&voiceName, "voice", "", "音色名（默认按语言取首个内置音色）")
	o.fs.StringVar(&language, "language", "en", "语言代码 en/fr/de/es/pt/it/ko/zh/ja")
	o.fs.StringVar(&outDir, "out-dir", "output", "输出目录")
	o.fs.StringVar(&output, "output", "", "单条文本的输出 wav 路径")
	o.fs.BoolVar(&stream, "stream", false, "流式合成：边生成边写入 wav")
	o.fs.BoolVar(&skipExisting, "skip-existing", false, "已存在且非空的输出 wav 跳过（用于续跑）")
	if !parseFlags(o, args) {
		return 0
	}
	pronDict, err := o.pronunciationDict()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}

	jobs, err := loadJobs(texts, input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}
	if len(jobs) == 0 {
		fmt.Fprintln(os.Stderr, "没有可合成的文本：请提供 --text 或 --input")
		return 2
	}
	if output != "" && len(jobs) != 1 {
		fmt.Fprintln(os.Stderr, "--output 只能用于单条文本；批量任务请用 --out-dir 或在 jsonl 中指定 output")
		return 2
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "创建输出目录失败: %v\n", err)
		return 2
	}

	eng, err := o.engine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载模型失败: %v\n", err)
		return 2
	}
	defer eng.Close()

	fmt.Printf("共 %d 条任务，输出目录: %s\n", len(jobs), outDir)
	failed, skipped := 0, 0
	startAll := time.Now()
	for idx, job := range jobs {
		lang := job.Language
		if lang == "" {
			lang = language
		}
		v := job.Voice
		if v == "" {
			v = voiceName
		}
		var outPath string
		switch {
		case output != "":
			outPath = output
		case job.Output != "":
			outPath = filepath.Join(outDir, job.Output)
		case job.ID != "":
			id := job.ID
			if !strings.EqualFold(filepath.Ext(id), ".wav") {
				id += ".wav"
			}
			outPath = filepath.Join(outDir, id)
		default:
			vLabel := v
			if vLabel == "" {
				vLabel = "default"
			}
			outPath = filepath.Join(outDir, fmt.Sprintf("%04d_%s_%s.wav", idx+1, lang, vLabel))
		}
		if skipExisting {
			if st, err := os.Stat(outPath); err == nil && st.Size() > 0 {
				skipped++
				fmt.Printf("[%d/%d] 已存在，跳过: %s\n", idx+1, len(jobs), outPath)
				continue
			}
		}
		displayVoice := v
		if displayVoice == "" {
			displayVoice = "default"
		}
		text := job.Text
		if len(text) > 60 {
			text = text[:60]
		}
		fmt.Printf("[%d/%d] %s/%s: %s\n", idx+1, len(jobs), lang, displayVoice, text)

		req := tts.SynthRequest{
			Text:     pronounce.Replace(job.Text, pronDict),
			Voice:    v,
			Language: lang,
			HasSeed:  job.Seed != nil || o.hasSeed(),
		}
		if job.Seed != nil {
			req.Seed = *job.Seed
		} else if o.hasSeed() {
			req.Seed = uint64(o.seed)
		}
		if err := synthOne(eng, req, outPath, stream); err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "    失败: %v\n", err)
		}
	}
	fmt.Printf("完成: 成功 %d 条，跳过 %d 条，失败 %d 条，总耗时 %.2fs\n",
		len(jobs)-failed-skipped, skipped, failed, time.Since(startAll).Seconds())
	if failed > 0 {
		return 1
	}
	return 0
}

// synthOne 合成一条文本并写入 wav；stream=true 时边生成边写并打印每块时间。
func synthOne(eng *tts.Engine, req tts.SynthRequest, outPath string, stream bool) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	if !stream {
		start := time.Now()
		res, err := eng.Synthesize(req)
		if err != nil {
			return err
		}
		elapsed := time.Since(start).Seconds()
		if err := os.WriteFile(outPath, tts.EncodeWAV16(res.PCM, res.SampleRate), 0o644); err != nil {
			return err
		}
		rtf := 0.0
		if res.DurationSeconds > 0 {
			rtf = elapsed / res.DurationSeconds
		}
		fmt.Printf("%s: %.2fs 音频, 耗时 %.2fs (RTF %.2f), 词 %d 个, 种子 %d\n",
			outPath, res.DurationSeconds, elapsed, rtf, len(res.Words), res.Seed)
		return nil
	}

	w, err := tts.NewWAVWriter(outPath, tts.SampleRate)
	if err != nil {
		return err
	}
	var (
		start      = time.Now()
		firstChunk float64
		chunks     int
		samples    int
		words      int
	)
	res, err := eng.SynthesizeStream(req, tts.StreamCallbacks{
		OnWords: func(ws []tts.Word) error { words += len(ws); return nil },
		OnAudio: func(chunk []float32) error {
			now := time.Since(start).Seconds()
			if chunks == 0 {
				firstChunk = now
			}
			if werr := w.Write(chunk); werr != nil {
				return werr
			}
			chunks++
			samples += len(chunk)
			fmt.Printf("    块 %d: +%.2fs 音频 (t=%.2fs)\n", chunks, float64(len(chunk))/float64(tts.SampleRate), now)
			return nil
		},
	})
	if err != nil {
		_ = w.Close()
		_ = os.Remove(outPath)
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	elapsed := time.Since(start).Seconds()
	duration := float64(samples) / float64(tts.SampleRate)
	rtf := 0.0
	if duration > 0 {
		rtf = elapsed / duration
	}
	if len(res.Words) > words {
		words = len(res.Words)
	}
	fmt.Printf("%s: %.2fs 音频, 耗时 %.2fs (RTF %.2f), 首块延迟 %.2fs, %d 块, 词 %d 个, 种子 %d\n",
		outPath, duration, elapsed, rtf, firstChunk, chunks, words, res.Seed)
	return nil
}
