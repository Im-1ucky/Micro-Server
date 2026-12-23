cmd := strings.TrimSpace(strings.ToLower(u.Message.Text))
cmd = strings.TrimSuffix(cmd, "@server_job_bot")
switch cmd {
case "/india":
	wantIndia = true
case "/foreign":
	wantForeign = true
}
