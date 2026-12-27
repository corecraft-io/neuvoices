package server

import (
	"testing"
	"time"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
)

func TestResolveSynthAppliesPronunciations(t *testing.T) {
	env := newTestEnv(t)
	env.cfg.TTS.Pronunciations = map[string]string{"A股": "诶股"}

	req, herr := env.srv.resolveSynthRequest(caller{OwnerID: "local", APIKey: true}, "A股市场今天大涨。", "hao", "zh", nil)
	if herr != nil {
		t.Fatalf("resolveSynthRequest: %+v", herr)
	}
	if req.Text != "诶股市场今天大涨。" {
		t.Fatalf("text=%q, want 诶股市场今天大涨。", req.Text)
	}
}

func TestWSPronunciationApplies(t *testing.T) {
	env := newTestEnv(t)
	env.cfg.TTS.Pronunciations = map[string]string{"A股": "诶股"}
	cookie := env.devLogin()

	conn, _, err := env.dialWS(cookie)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	seed := uint64(42)
	sendWS(t, conn, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Start{Start: &pb.StartSynthesis{
		Text:     "A股市场",
		Voice:    "hao",
		Language: "zh",
		Seed:     &seed,
	}}})

	var (
		done      bool
		firstWord string
		wordCount int
		wsErr     string
	)
	for {
		msg, err := readWS(conn, 10*time.Second)
		if err != nil {
			t.Fatalf("read ws: %v", err)
		}
		switch p := msg.Payload.(type) {
		case *pb.WsServerMessage_Words:
			for _, w := range p.Words.Words {
				if firstWord == "" {
					firstWord = w.Text
				}
				wordCount++
			}
		case *pb.WsServerMessage_Done:
			done = true
		case *pb.WsServerMessage_Error:
			wsErr = p.Error.Code + ": " + p.Error.Message
		}
		if done || wsErr != "" {
			break
		}
	}
	if wsErr != "" {
		t.Fatalf("ws error: %s", wsErr)
	}
	if !done || wordCount == 0 {
		t.Fatalf("done=%v words=%d", done, wordCount)
	}
	if firstWord != "ei2" {
		t.Fatalf("first word=%q, want ei2（A股应替换为诶股）", firstWord)
	}
}
