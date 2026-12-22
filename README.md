# Headless ARM Micro-Server

An always-on, low-power headless ARM node (693 MiB RAM, no root or container runtime) engineered for lightweight web hosting, zero-trust networking, and cron-scheduled Go automation.

## Architecture

```text
Workstation (Arch Linux) ──┐
                           ├── Tailscale (WireGuard mesh) ── Headless ARM Node (693 MiB RAM)
Phone (Termius / SSH)    ──┘                                     ├── OpenSSH (key-only)
                                                                 ├── crond + flock wrapper
                                                                 ├── job-radar (Go + SQLite) → Telegram Bot API
                                                                 └── Lightweight web hosting (reverse tunnel)
