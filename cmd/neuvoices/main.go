// Command neuvoices 是 NeuTTS Mini 1 的命令行 TTS 工具（与 Web 服务共用 internal/tts 推理层）。
// 离线直接生成 WAV，不依赖后端服务。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/corecraft-io/neuvoices/internal/pronounce"
	"github.com/corecraft-io/neuvoices/internal/tts"
	"github.com/corecraft-io/neuvoices/internal/voice"
)

const version = "0.1.0"

const usageText = `neuvoices - NeuTTS Mini 1 命令行 TTS 工具

用法:
  neuvoices synth   [flags]        单条或批量合成 WAV（txt/jsonl/分段 JSON）
  neuvoices voices  [flags]        列出内置与克隆音色
  neuvoices clone   [flags]        克隆音色并可选试听
  neuvoices version                显示版本

公共 flag（synth / clone 均支持）:
  --model-dir DIR          模型目录（默认 ./models 或 ../neutts-mini-1，可用 NEUVOICES_MODEL_DIR）
  --voices-dir DIR         内置音色目录（默认 ./assets/voices）
  --frontend-data-dir DIR  文本前端数据目录（默认 ./assets/neutts-data）
  --data-dir DIR           应用数据目录（克隆音色，默认 ./data）
  --threads N              CPU 线程数，0 为自动
  --neural-engine MODE     background | wait | off（默认 background）
  --seed N                 固定随机种子（默认随机）
  --pronunciation FROM=TO  发音替换（可重复，如 "A股=诶股"；也可用环境变量 NEUVOICES_PRONUNCIATIONS JSON）

运行 "neuvoices <子命令> -h" 查看各子命令完整参数。
`

// stringList 支持可重复的字符串 flag。
type stringList []string

func (s *stringList) String() string     { return fmt.Sprint([]string(*s)) }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

type options struct {
	fs              *flag.FlagSet
	modelDir        string
	voicesDir       string
	frontendDataDir string
	appDataDir      string
	threads         int
	neuralEngine    string
	seed            int64
	pronunciation   stringList
}

func defaultDir(envName string, candidates ...string) string {
	if v := os.Getenv(envName); v != "" {
		return v
	}
	var all []string
	all = append(all, candidates...)
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, c := range candidates {
			all = append(all, filepath.Join(dir, c))
		}
	}
	for _, c := range all {
		if _, err := os.Stat(c); err == nil {
			return filepath.Clean(c)
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return ""
}

func newOptions(name string) *options {
	o := &options{}
	o.fs = flag.NewFlagSet(name, flag.ContinueOnError)
	o.fs.StringVar(&o.modelDir, "model-dir",
		defaultDir("NEUVOICES_MODEL_DIR", "models", filepath.Join("..", "neutts-mini-1")), "模型目录（含 neutts-*.gguf）")
	o.fs.StringVar(&o.voicesDir, "voices-dir",
		defaultDir("NEUVOICES_VOICES_DIR", filepath.Join("assets", "voices"), filepath.Join("..", "assets", "voices")), "内置音色目录")
	o.fs.StringVar(&o.frontendDataDir, "frontend-data-dir",
		defaultDir("NEUVOICES_FRONTEND_DATA_DIR", filepath.Join("assets", "neutts-data"), filepath.Join("..", "assets", "neutts-data")), "文本前端数据目录（neutts-data）")
	o.fs.StringVar(&o.appDataDir, "data-dir",
		defaultDir("NEUVOICES_DATA_DIR", "data"), "应用数据目录（克隆音色）")
	o.fs.IntVar(&o.threads, "threads", 0, "CPU 线程数，0 为自动")
	o.fs.StringVar(&o.neuralEngine, "neural-engine", "background", "background | wait | off")
	o.fs.Int64Var(&o.seed, "seed", -1, "固定随机种子（默认随机）")
	o.fs.Var(&o.pronunciation, "pronunciation", `发音替换规则 FROM=TO（可重复，如 "A股=诶股"）`)
	return o
}

func (o *options) hasSeed() bool { return o.seed >= 0 }

// pronunciationDict 合并环境变量 NEUVOICES_PRONUNCIATIONS（JSON）与 --pronunciation 参数（后者优先）。
func (o *options) pronunciationDict() (map[string]string, error) {
	dict := map[string]string{}
	if raw := strings.TrimSpace(os.Getenv("NEUVOICES_PRONUNCIATIONS")); raw != "" {
		parsed, err := pronounce.ParseJSON(raw)
		if err != nil {
			return nil, fmt.Errorf("环境变量 NEUVOICES_PRONUNCIATIONS 解析失败: %w", err)
		}
		for from, to := range parsed {
			dict[from] = to
		}
	}
	for _, rule := range o.pronunciation {
		idx := strings.Index(rule, "=")
		if idx <= 0 || idx == len(rule)-1 {
			return nil, fmt.Errorf(`--pronunciation 需要 FROM=TO 格式（例如 "A股=诶股"），收到 %q`, rule)
		}
		from := strings.TrimSpace(rule[:idx])
		to := strings.TrimSpace(rule[idx+1:])
		if from == "" || to == "" {
			return nil, fmt.Errorf(`--pronunciation 的原文和读法都不能为空，收到 %q`, rule)
		}
		dict[from] = to
	}
	if err := pronounce.Validate(dict); err != nil {
		return nil, fmt.Errorf("发音词典无效: %w", err)
	}
	return dict, nil
}

func (o *options) engine() (*tts.Engine, error) {
	eng, err := tts.Open(tts.Config{
		ModelDir:     o.modelDir,
		VoicesDir:    o.voicesDir,
		DataDir:      o.frontendDataDir,
		Threads:      o.threads,
		NeuralEngine: o.neuralEngine,
	})
	if err != nil {
		return nil, err
	}
	// 注册 CLI 本地克隆音色（<data-dir>/voices/local/），使其可直接用于 --voice。
	store := o.store()
	if cloned, err := store.ListCloned(voice.LocalOwner); err == nil {
		for _, c := range cloned {
			_ = eng.RegisterVoice(tts.VoiceSpec{
				Name:       c.Name,
				Path:       store.AudioPath(voice.LocalOwner, c.Name),
				Language:   c.Language,
				Transcript: c.Transcript,
			})
		}
	}
	return eng, nil
}

func (o *options) store() *voice.Store {
	return voice.NewStore(o.voicesDir, o.appDataDir)
}

func parseFlags(o *options, args []string) bool {
	if err := o.fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return false
		}
		fmt.Fprintf(os.Stderr, "参数错误: %v\n", err)
		os.Exit(2)
	}
	return true
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usageText)
		return 2
	}
	switch args[0] {
	case "synth":
		return runSynth(args[1:])
	case "voices":
		return runVoices(args[1:])
	case "clone":
		return runClone(args[1:])
	case "version", "--version", "-v":
		fmt.Println("neuvoices", version)
		return 0
	case "help", "-h", "--help":
		fmt.Print(usageText)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n\n%s", args[0], usageText)
		return 2
	}
}

func runVoices(args []string) int {
	o := newOptions("voices")
	asJSON := o.fs.Bool("json", false, "以 JSON 输出")
	if !parseFlags(o, args) {
		return 0
	}
	store := o.store()
	builtin, err := store.BuiltinList()
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取内置音色失败: %v\n", err)
		return 2
	}
	cloned, err := store.ListCloned("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取克隆音色失败: %v\n", err)
		return 2
	}

	if *asJSON {
		type item struct {
			Name       string `json:"name"`
			Language   string `json:"language"`
			Kind       string `json:"kind"`
			Transcript string `json:"transcript"`
			OwnerID    string `json:"ownerId,omitempty"`
			CreatedAt  string `json:"createdAt,omitempty"`
		}
		out := struct {
			Voices []item `json:"voices"`
		}{}
		for _, b := range builtin {
			out.Voices = append(out.Voices, item{Name: b.Name, Language: b.Language, Kind: voice.KindBuiltin, Transcript: b.Transcript})
		}
		for _, c := range cloned {
			out.Voices = append(out.Voices, item{Name: c.Name, Language: c.Language, Kind: c.Kind, Transcript: c.Transcript, OwnerID: c.OwnerID, CreatedAt: c.CreatedAt})
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return 0
	}

	fmt.Printf("内置音色（%d）:\n", len(builtin))
	for _, b := range builtin {
		fmt.Printf("  %-10s %-3s  %q\n", b.Name, b.Language, b.Transcript)
	}
	fmt.Printf("克隆音色（%d）:\n", len(cloned))
	for _, c := range cloned {
		fmt.Printf("  %-10s %-3s  owner=%s  created=%s  %q\n", c.Name, c.Language, c.OwnerID, c.CreatedAt, c.Transcript)
	}
	return 0
}

func runClone(args []string) int {
	o := newOptions("clone")
	var name, audio, transcript, language, saveAs, outDir string
	var say stringList
	o.fs.StringVar(&name, "name", "", "克隆音色名称（2~20 字符，不能与内置音色重名）")
	o.fs.StringVar(&audio, "audio", "", "参考录音 wav（5~8 秒单人），或已保存的 .mtv")
	o.fs.StringVar(&transcript, "transcript", "", "参考录音的完整文字稿，需逐字一致")
	o.fs.StringVar(&language, "language", "en", "参考录音语言")
	o.fs.StringVar(&saveAs, "save-as", "", "音色保存路径（.mtv），默认 <data-dir>/voices/local/<name>.mtv")
	o.fs.Var(&say, "say", "用克隆音色合成的试听文本（可重复）")
	o.fs.StringVar(&outDir, "out-dir", "output", "试听输出目录")
	if !parseFlags(o, args) {
		return 0
	}
	if name == "" || audio == "" || transcript == "" {
		fmt.Fprintln(os.Stderr, "clone 需要 --name、--audio、--transcript")
		return 2
	}
	pronDict, err := o.pronunciationDict()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}
	if err := voice.ValidateName(name); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}
	store := o.store()
	builtin, _ := store.BuiltinMap()
	if _, exists := builtin[name]; exists {
		fmt.Fprintf(os.Stderr, "音色名 %q 与内置音色重名，请换一个名称\n", name)
		return 2
	}
	if _, err := os.Stat(audio); err != nil {
		fmt.Fprintf(os.Stderr, "参考文件不存在: %v\n", err)
		return 2
	}

	eng, err := o.engine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载模型失败: %v\n", err)
		return 2
	}
	defer eng.Close()

	lower := strings.ToLower(audio)
	mtvPath := audio
	if strings.HasSuffix(lower, ".mtv") {
		if saveAs != "" {
			fmt.Fprintln(os.Stderr, "--save-as 仅用于从录音创建音色；复用 .mtv 时不要传入")
			return 2
		}
		if err := eng.RegisterVoice(tts.VoiceSpec{Name: name, Path: audio, Language: language, Transcript: transcript}); err != nil {
			fmt.Fprintf(os.Stderr, "加载音色失败: %v\n", err)
			return 2
		}
		fmt.Printf("已加载已保存的音色: %s\n", audio)
	} else {
		wavRaw, err := os.ReadFile(audio)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取参考录音失败: %v\n", err)
			return 2
		}
		samples, rate, err := tts.DecodeWAV(wavRaw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "解析 WAV 失败: %v\n", err)
			return 2
		}
		mtvPath = saveAs
		if mtvPath == "" {
			mtvPath = store.AudioPath(voice.LocalOwner, name)
		}
		if err := os.MkdirAll(filepath.Dir(mtvPath), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "创建目录失败: %v\n", err)
			return 2
		}
		warnings, err := eng.CloneVoice(tts.CloneRequest{
			Name:         name,
			Transcript:   transcript,
			Language:     language,
			Samples:      samples,
			SampleRate:   rate,
			OutPath:      mtvPath,
			RegisterName: name,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "克隆失败: %v\n", err)
			return 1
		}
		for _, msg := range tts.WarningMessages(warnings) {
			fmt.Fprintf(os.Stderr, "警告: %s\n", msg)
		}
		if saveAs == "" {
			if err := store.SaveCloned(voice.Cloned{
				Name:       name,
				Language:   language,
				Transcript: transcript,
				OwnerID:    voice.LocalOwner,
			}); err != nil {
				fmt.Fprintf(os.Stderr, "保存音色元数据失败: %v\n", err)
				return 1
			}
		}
		fmt.Printf("音色已克隆并保存: %s\n", mtvPath)
	}

	failed := 0
	for i, text := range say {
		outPath := filepath.Join(outDir, fmt.Sprintf("%s_%02d.wav", name, i+1))
		req := tts.SynthRequest{
			Text:     pronounce.Replace(text, pronDict),
			Voice:    name,
			Language: language,
			HasSeed:  o.hasSeed(),
		}
		if o.hasSeed() {
			req.Seed = uint64(o.seed)
		}
		if err := synthOne(eng, req, outPath, false); err != nil {
			fmt.Fprintf(os.Stderr, "    失败: %v\n", err)
			failed++
		}
	}
	if failed > 0 {
		return 1
	}
	return 0
}
