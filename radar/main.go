package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Source struct {
	Company string `json:"company"`
	Type    string `json:"type"` // "greenhouse" or "lever"
	Slug    string `json:"slug"`
}

type Job struct {
	ID       string
	Company  string
	Title    string
	Location string
	URL      string
}

type ghResponse struct {
	Jobs []struct {
		ID          int64  `json:"id"`
		Title       string `json:"title"`
		AbsoluteURL string `json:"absolute_url"`
		Location    struct {
			Name string `json:"name"`
		} `json:"location"`
	} `json:"jobs"`
}

type leverPosting struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	HostedURL  string `json:"hostedUrl"`
	Categories struct {
		Location string `json:"location"`
	} `json:"categories"`
}

type remotiveResponse struct {
	Jobs []struct {
		ID                        int64  `json:"id"`
		Title                     string `json:"title"`
		CompanyName               string `json:"company_name"`
		CandidateRequiredLocation string `json:"candidate_required_location"`
		URL                       string `json:"url"`
	} `json:"jobs"`
}

type remoteOKJob struct {
	ID       string `json:"id"`
	Position string `json:"position"`
	Company  string `json:"company"`
	Location string `json:"location"`
	URL      string `json:"url"`
}

var (
	includeKeywords = []string{
		"sde", "sde 1", "sde i", "software engineer", "software development engineer", "software developer",
		"full stack", "fullstack", "frontend", "react", "backend",
		"golang", "android", "kotlin", "devops", "data engineer",
		"forward deployed", "fde",
		"intern", "internship", "fresher", "entry level", "entry-level",
		"no experience", "new grad", "graduate", "trainee", "apprentice",
		"junior", "jr ", "jr.", "associate engineer", "associate software", "2027",
	}
	excludeKeywords = []string{
		"senior", "sr ", "sr.", "staff", "lead", "principal",
		"manager", "director", "architect", "sde ii", "sde iii", "sde iv",
		" ii", " iii", " iv", "sdet", "3+", "4+", "5+",
		"operations", "people support", "recruitment", "fraud", "credit risk",
	}
	locKeywords = []string{
		"india", "bengaluru", "bangalore", "gurugram", "gurgaon",
		"hyderabad", "mumbai", "pune", "noida",
		"worldwide", "anywhere", "apac", "asia", "global",
	}
	excludeLocKeywords = []string{
		"us-remote", "us - remote", "remote in us", "remote - us",
		"remote - brazil", "canada-remote", "remote in the us",
		"remote - california", "remote - arizona", "remote - texas",
		"remote - new york", "remote - massachusetts", "remote - virginia",
	}
)

func hasStandaloneWord(text, word string) bool {
	padded := " " + strings.NewReplacer("/", " ", "-", " ", ",", " ", "(", " ", ")", " ").Replace(text) + " "
	return strings.Contains(padded, " "+word+" ")
}

func matchesFilter(title, location string, includeForeign bool) bool {
	t := strings.ToLower(title)
	l := strings.ToLower(location)

	for _, bad := range excludeKeywords {
		if strings.Contains(t, bad) {
			return false
		}
	}
	hasRole := hasStandaloneWord(t, "go")
	if !hasRole {
		for _, good := range includeKeywords {
			if strings.Contains(t, good) {
				hasRole = true
				break
			}
		}
	}
	if !hasRole {
		return false
	}

	if includeForeign || strings.TrimSpace(l) == "" {
		return true
	}

	for _, loc := range locKeywords {
		if strings.Contains(l, loc) {
			return true
		}
	}
	for _, badLoc := range excludeLocKeywords {
		if strings.Contains(l, badLoc) {
			return false
		}
	}
	return strings.TrimSpace(l) == "remote" || strings.Contains(l, "remote - india")
}

func doGet(client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "radar/1.0")
	return client.Do(req)
}

func fetchSource(client *http.Client, s Source, includeForeign bool) ([]Job, error) {
	var jobs []Job
	switch s.Type {
	case "greenhouse":
		url := fmt.Sprintf("https://boards-api.greenhouse.io/v1/boards/%s/jobs", s.Slug)
		resp, err := doGet(client, url)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("http %d", resp.StatusCode)
		}
		var data ghResponse
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			return nil, err
		}
		for _, j := range data.Jobs {
			if matchesFilter(j.Title, j.Location.Name, includeForeign) {
				jobs = append(jobs, Job{
					ID:       fmt.Sprintf("gh-%s-%d", s.Slug, j.ID),
					Company:  s.Company,
					Title:    j.Title,
					Location: j.Location.Name,
					URL:      j.AbsoluteURL,
				})
			}
		}
	case "lever":
		url := fmt.Sprintf("https://api.lever.co/v0/postings/%s?mode=json", s.Slug)
		resp, err := doGet(client, url)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("http %d", resp.StatusCode)
		}
		var data []leverPosting
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			return nil, err
		}
		for _, j := range data {
			if matchesFilter(j.Text, j.Categories.Location, includeForeign) {
				jobs = append(jobs, Job{
					ID:       fmt.Sprintf("lv-%s-%s", s.Slug, j.ID),
					Company:  s.Company,
					Title:    j.Text,
					Location: j.Categories.Location,
					URL:      j.HostedURL,
				})
			}
		}
	}
	return jobs, nil
}

func fetchRemotive(client *http.Client, includeForeign bool) ([]Job, error) {
	resp, err := doGet(client, "https://remotive.com/api/remote-jobs?category=software-dev")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	var data remotiveResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	var jobs []Job
	for _, j := range data.Jobs {
		if matchesFilter(j.Title, j.CandidateRequiredLocation, includeForeign) {
			jobs = append(jobs, Job{
				ID:       fmt.Sprintf("rm-%d", j.ID),
				Company:  j.CompanyName,
				Title:    j.Title,
				Location: j.CandidateRequiredLocation,
				URL:      j.URL,
			})
		}
	}
	return jobs, nil
}

func fetchRemoteOK(client *http.Client, includeForeign bool) ([]Job, error) {
	resp, err := doGet(client, "https://remoteok.com/api")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	var raw []remoteOKJob
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	var jobs []Job
	for _, j := range raw {
		if j.ID == "" || j.Position == "" {
			continue
		}
		loc := j.Location
		if loc == "" {
			loc = "Remote"
		}
		if matchesFilter(j.Position, loc, includeForeign) {
			jobs = append(jobs, Job{
				ID:       fmt.Sprintf("ro-%s", j.ID),
				Company:  j.Company,
				Title:    j.Position,
				Location: loc,
				URL:      j.URL,
			})
		}
	}
	return jobs, nil
}

func sendTelegram(client *http.Client, token, chatID string, j Job) error {
	if token == "" || chatID == "" {
		return nil
	}
	text := fmt.Sprintf("🚀 %s — %s\n📍 %s\n🔗 %s", j.Company, j.Title, j.Location, j.URL)
	payload, _ := json.Marshal(map[string]string{
		"chat_id": chatID,
		"text":    text,
	})
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
	resp, err := client.Post(url, "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram http %d", resp.StatusCode)
	}
	return nil
}

func initDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS jobs (
			id TEXT PRIMARY KEY,
			company TEXT,
			title TEXT,
			location TEXT,
			url TEXT,
			seen_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
	`)
	return db, err
}

func main() {
	start := time.Now()
	includeForeign := strings.EqualFold(os.Getenv("INCLUDE_FOREIGN"), "true")

	raw, err := os.ReadFile("sources.json")
	if err != nil {
		log.Fatalf("read sources.json: %v", err)
	}
	var sources []Source
	if err := json.Unmarshal(raw, &sources); err != nil {
		log.Fatalf("parse sources.json: %v", err)
	}

	db, err := initDB("jobs.db")
	if err != nil {
		log.Fatalf("init sqlite: %v", err)
	}
	defer db.Close()

	client := &http.Client{Timeout: 12 * time.Second}
	results := make(chan Job, 128)

	var wg sync.WaitGroup
	for _, s := range sources {
		wg.Add(1)
		go func(src Source) {
			defer wg.Done()
			jobs, err := fetchSource(client, src, includeForeign)
			if err != nil {
				log.Printf("[WARN] %s (%s): %v", src.Company, src.Type, err)
				return
			}
			for _, j := range jobs {
				results <- j
			}
		}(s)
	}

	aggregators := []struct {
		name string
		fn   func(*http.Client, bool) ([]Job, error)
	}{
		{"Remotive", fetchRemotive},
		{"RemoteOK", fetchRemoteOK},
	}
	for _, agg := range aggregators {
		wg.Add(1)
		go func(name string, fn func(*http.Client, bool) ([]Job, error)) {
			defer wg.Done()
			jobs, err := fn(client, includeForeign)
			if err != nil {
				log.Printf("[WARN] %s: %v", name, err)
				return
			}
			for _, j := range jobs {
				results <- j
			}
		}(agg.name, agg.fn)
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	tx, err := db.Begin()
	if err != nil {
		log.Fatalf("begin tx: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO jobs (id, company, title, location, url) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		log.Fatalf("prepare stmt: %v", err)
	}

	var newJobs []Job
	for j := range results {
		res, err := stmt.Exec(j.ID, j.Company, j.Title, j.Location, j.URL)
		if err != nil {
			log.Printf("[ERR] insert %s: %v", j.ID, err)
			continue
		}
		if rows, _ := res.RowsAffected(); rows > 0 {
			newJobs = append(newJobs, j)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		log.Fatalf("commit tx: %v", err)
	}

	botToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	chatID := os.Getenv("TELEGRAM_CHAT_ID")
	for _, j := range newJobs {
		log.Printf("[NEW] %s | %s (%s)", j.Company, j.Title, j.Location)
		if err := sendTelegram(client, botToken, chatID, j); err != nil {
			log.Printf("[ERR] telegram %s: %v", j.ID, err)
		}
		time.Sleep(500 * time.Millisecond)
	}

	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	log.Printf("[DONE] %d sources + %d aggregators | foreign=%v | %d new alerts | %.2f MB heap | %s",
		len(sources), len(aggregators), includeForeign, len(newJobs), float64(m.HeapAlloc)/1024/1024, time.Since(start).Round(time.Millisecond))
}
