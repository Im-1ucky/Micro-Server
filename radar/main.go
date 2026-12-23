package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"os"
	"runtime"
	"sort"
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

type tgErrorResp struct {
	OK          bool   `json:"ok"`
	Description string `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

type digestChunk struct {
	text string
	jobs []Job
}

var (
	ist             = time.FixedZone("IST", 5*3600+30*60)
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

func normalizeCity(loc string) string {
	l := strings.ToLower(loc)
	switch {
	case strings.Contains(l, "mumbai"), strings.Contains(l, "navi mumbai"), strings.Contains(l, "thane"):
		return "Mumbai"
	case strings.Contains(l, "delhi"), strings.Contains(l, "noida"), strings.Contains(l, "gurgaon"), strings.Contains(l, "gurugram"), strings.Contains(l, "ncr"):
		return "Delhi NCR"
	case strings.Contains(l, "bengaluru"), strings.Contains(l, "bangalore"):
		return "Bengaluru"
	case strings.Contains(l, "hyderabad"):
		return "Hyderabad"
	case strings.Contains(l, "pune"):
		return "Pune"
	case strings.Contains(l, "chennai"):
		return "Chennai"
	case strings.Contains(l, "remote"):
		return "Remote"
	default:
		trimmed := strings.TrimSpace(loc)
		if trimmed == "" {
			return "Other"
		}
		first := strings.Split(trimmed, ";")[0]
		return strings.TrimSpace(first)
	}
}

func buildDigestChunks(jobs []Job) []digestChunk {
	if len(jobs) == 0 {
		return nil
	}

	grouped := make(map[string][]Job)
	for _, j := range jobs {
		city := normalizeCity(j.Location)
		grouped[city] = append(grouped[city], j)
	}

	priority := map[string]int{
		"Mumbai":    1,
		"Delhi NCR": 2,
		"Bengaluru": 3,
		"Hyderabad": 4,
		"Pune":      5,
		"Chennai":   6,
		"Remote":    7,
	}
	cities := make([]string, 0, len(grouped))
	for c := range grouped {
		cities = append(cities, c)
	}
	sort.Slice(cities, func(i, j int) bool {
		pi, oki := priority[cities[i]]
		pj, okj := priority[cities[j]]
		if oki && okj {
			return pi < pj
		}
		if oki != okj {
			return oki
		}
		return cities[i] < cities[j]
	})

	stamp := time.Now().In(ist).Format("02 Jan 15:04 IST")
	var chunks []digestChunk
	var b strings.Builder
	var curJobs []Job
	b.WriteString(fmt.Sprintf("<b>Jobs found: %d</b> | %s\n\n", len(jobs), stamp))

	flush := func() {
		if len(curJobs) > 0 {
			chunks = append(chunks, digestChunk{text: b.String(), jobs: curJobs})
			b.Reset()
			curJobs = nil
		}
	}

	for _, city := range cities {
		header := fmt.Sprintf("<b>%s</b>\n", html.EscapeString(city))
		if b.Len()+len(header) > 3500 && len(curJobs) > 0 {
			flush()
		}
		b.WriteString(header)

		for idx, j := range grouped[city] {
			line := fmt.Sprintf("%d. <a href=\"%s\">%s</a> — %s\n",
				idx+1,
				html.EscapeString(j.URL),
				html.EscapeString(j.Title),
				html.EscapeString(j.Company),
			)
			if b.Len()+len(line) > 3500 && len(curJobs) > 0 {
				flush()
				b.WriteString(fmt.Sprintf("<b>%s (cont.)</b>\n", html.EscapeString(city)))
			}
			b.WriteString(line)
			curJobs = append(curJobs, j)
		}
		b.WriteString("\n")
	}
	flush()
	return chunks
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

func sendTelegramHTML(client *http.Client, token, chatID, text string) error {
	if token == "" || chatID == "" {
		return nil
	}
	payload, _ := json.Marshal(map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	})
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)

	for attempt := 0; attempt < 3; attempt++ {
		resp, err := client.Post(url, "application/json", bytes.NewReader(payload))
		if err != nil {
			if attempt < 2 {
				time.Sleep(2 * time.Second)
				continue
			}
			return err
		}

		if resp.StatusCode == http.StatusOK {
			resp.Body.Close()
			return nil
		}

		var errBody tgErrorResp
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		resp.Body.Close()

		if resp.StatusCode == http.StatusTooManyRequests && attempt < 2 {
			wait := errBody.Parameters.RetryAfter
			if wait <= 0 {
				wait = 5
			}
			log.Printf("[WARN] telegram 429, retrying in %ds", wait)
			time.Sleep(time.Duration(wait+1) * time.Second)
			continue
		}
		return fmt.Errorf("telegram http %d: %s", resp.StatusCode, errBody.Description)
	}
	return fmt.Errorf("telegram send failed after retries")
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

func isSeen(db *sql.DB, id string) (bool, error) {
	var exists int
	err := db.QueryRow(`SELECT 1 FROM jobs WHERE id = ?`, id).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func markSeen(db *sql.DB, jobs []Job) error {
	if len(jobs) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO jobs (id, company, title, location, url) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, j := range jobs {
		if _, err := stmt.Exec(j.ID, j.Company, j.Title, j.Location, j.URL); err != nil {
			log.Printf("[ERR] insert %s: %v", j.ID, err)
		}
	}
	return tx.Commit()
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

	seenInRun := make(map[string]bool)
	var newJobs []Job
	for j := range results {
		if seenInRun[j.ID] {
			continue
		}
		seenInRun[j.ID] = true

		seen, err := isSeen(db, j.ID)
		if err != nil {
			log.Printf("[ERR] check %s: %v", j.ID, err)
			continue
		}
		if !seen {
			newJobs = append(newJobs, j)
		}
	}

	botToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	chatID := os.Getenv("TELEGRAM_CHAT_ID")
	chunks := buildDigestChunks(newJobs)

	var savedCount int
	for i, c := range chunks {
		if err := sendTelegramHTML(client, botToken, chatID, c.text); err != nil {
			log.Printf("[ERR] telegram digest chunk %d/%d: %v", i+1, len(chunks), err)
			continue
		}
		if err := markSeen(db, c.jobs); err != nil {
			log.Printf("[ERR] commit chunk %d/%d: %v", i+1, len(chunks), err)
		}
		savedCount += len(c.jobs)
		if i < len(chunks)-1 {
			time.Sleep(1500 * time.Millisecond)
		}
	}

	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	log.Printf("[DONE] %d sources + %d aggregators | foreign=%v | %d new alerts (%d chunks) | %.2f MB heap | %s",
		len(sources), len(aggregators), includeForeign, savedCount, len(chunks), float64(m.HeapAlloc)/1024/1024, time.Since(start).Round(time.Millisecond))
}
