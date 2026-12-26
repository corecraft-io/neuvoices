package tts

// 与 neutts.h 中 NEUTTS_VOICE_WARN_* 位一致。
const (
	WarnShort      uint32 = 1 << 0
	WarnLong       uint32 = 1 << 1
	WarnEdgeNoise  uint32 = 1 << 2
	WarnTiming     uint32 = 1 << 3
	WarnTranscript uint32 = 1 << 4
	WarnNoisy      uint32 = 1 << 5
	WarnPhone      uint32 = 1 << 6
	WarnEcho       uint32 = 1 << 7
)

// WarningMessages 把位掩码转成给用户的中文建议。
func WarningMessages(bits uint32) []string {
	var out []string
	add := func(bit uint32, msg string) {
		if bits&bit != 0 {
			out = append(out, msg)
		}
	}
	add(WarnShort, "参考录音少于 3 秒，克隆出的音色相似度会降低；建议使用 5~8 秒录音。")
	add(WarnLong, "参考录音超过 15 秒，每次合成会变慢；5~8 秒即可。")
	add(WarnEdgeNoise, "录音首尾可能有多余声音，建议裁剪掉第一个词之前和最后一个词之后的部分。")
	add(WarnTiming, "部分词的时间戳可能不准确。")
	add(WarnTranscript, "文字稿与录音内容可能不一致，请检查是否逐字一致。")
	add(WarnNoisy, "录音有稳定噪声，克隆出的音色也会带噪声，建议在安静环境重录。")
	add(WarnPhone, "录音音质像电话（缺少 4kHz 以上声音），克隆音色也会如此，建议使用 16kHz 以上麦克风。")
	add(WarnEcho, "录音回声较多，建议靠近麦克风重录。")
	return out
}
