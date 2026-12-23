package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type updatesResp struct {
	OK     bool `json:"ok"`
	Result []struct {
		UpdateID int64 `json:"update_id"`
		Message  struct {
			Text string `json:"text"`
			Chat struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"message"`
	} `json:"result"`
}

const offsetFile = "offset.txt"

func loadOffset() int64 {
	b, err := os.ReadFile(offsetFile)
	if err != nil {
		return 0
	}
	v, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return v
}

func saveOffset(offset int64) {
	_ = os.WriteFile(offsetFile, []byte(strconv.FormatInt(offset, 10)), 0600)
}

func reply(client *http.Client, token, chatID, text string) {
	payload, _ := json.Marshal(map[string]string{
		"chat_id": chatID,
		"text":    text,
	})
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
	resp, err := client.Post(url, "application/json", bytes.NewReader(payload))
	if err != nil {
		log.Printf("[WARN] reply failed: %v", err)
		return
	}
	resp.Body.Close()
}

func runScan(mode string) string {
	cmd := exec.Command("./run.sh", mode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Sprintf("%s scan failed: %v", mode, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return fmt.Sprintf("%s scan skipped (already running)", mode)
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "[DONE]") {
			return fmt.Sprintf("[%s] %s", mode, lines[i])
		}
	}
	return fmt.Sprintf("%s scan done", mode)
}

func main() {
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	chatIDStr := os.Getenv("TELEGRAM_CHAT_ID")
	allowedID, err := strconv.ParseInt(chatIDStr, 10, 64)
	if token == "" || err != nil {
		log.Fatal("TELEGRAM_BOT_TOKEN and numeric TELEGRAM_CHAT_ID must be set")
	}

	pollClient := &http.Client{Timeout: 45 * time.Second}
	msgClient := &http.Client{Timeout: 15 * time.Second}

	offset := loadOffset()
	log.Printf("[LISTENER] started (offset=%d)", offset)

	for {
		url := fmt.Sprintf("https://api.telegram.org/bot%s/getUpdates?offset=%d&timeout=30", token, offset)
		resp, err := pollClient.Get(url)
		if err != nil {
			log.Printf("[WARN] getUpdates: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}

		var data updatesResp
		err = json.NewDecoder(resp.Body).Decode(&data)
		resp.Body.Close()
		if err != nil || !data.OK {
			log.Printf("[WARN] bad getUpdates response: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}

		if len(data.Result) == 0 {
			continue
		}

		var wantIndia, wantForeign bool
		for _, u := range data.Result {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			if u.Message.Chat.ID != allowedID {
				continue
			}
			cmd := strings.TrimSpace(strings.ToLower(u.Message.Text))
			cmd = strings.TrimSuffix(cmd, "@server_job_bot")
			switch cmd {
			case "/india":
				wantIndia = true
			case "/foreign":
				wantForeign = true
			}
		}

		saveOffset(offset)

		if wantIndia {
			reply(msgClient, token, chatIDStr, runScan("india"))
		}
		if wantForeign {
			reply(msgClient, token, chatIDStr, runScan("foreign"))
		}
	}
}
