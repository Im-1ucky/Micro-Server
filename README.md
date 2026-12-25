# 🖥️ Headless ARM Micro-Server

An always-on, low-power headless Linux server repurposed from consumer ARM hardware for zero-trust networking, cron-scheduled Go automation scripts and lightweight web hosting.

## 🌍 Origin & Open-Source Contribution

This project started with independent firmware research: documenting **persistent wireless ADB access** and broadcast-receiver behavior on locked-down ARM hardware without root privileges.

- **Credited Upstream:** Documented and shared with the open-source community in [`naviyanka/EnableGreyedADB`](https://github.com/naviyanka/EnableGreyedADB/tree/master/skyworth-hy0001)
- **Baseline Verification:** Submitted verified system-property and build fingerprints in [PR #23](https://github.com/naviyanka/EnableGreyedADB/pull/23), helping establish a known-working baseline against newer firmware revisions where the mechanism appears restricted.

---

## 🏗️ Architecture

```text
Workstation (Arch Linux) ──┐
                           ├── Tailscale (WireGuard mesh) ── Headless ARM Node
Phone (SSH)              ──┘                                     ├── OpenSSH (key-only)
                                                                 ├── crond + flock wrapper
                                                                 ├── radar (Go + SQLite)
                                                                 └── Lightweight web hosting (reverse tunnel)
```

---

## ⚙️ Engineering Under Constraints

| Constraint | Solution |
| :--- | :--- |
| **Locked-down OEM firmware (no root)** | Persistent wireless ADB + unprivileged Linux userland |
| **Behind ISP NAT (no port forwarding)** | Zero-trust **Tailscale (WireGuard)** mesh for private SSH + reverse tunnels for public web endpoints |
| **Concurrent state writes** | Embedded **SQLite** with concurrency locking to safely persist automated polling results |

---

## 🚀 Running Services

- **`radar` (Go + SQLite):** Cron-scheduled service for concurrent JSON API polling, deduplication and alerts with persistent state stored locally in SQLite and heavy workloads offloaded to my Arch Linux workstation.
- **Remote Administration:** Key-only `OpenSSH` accessible strictly over the Tailscale mesh from my Arch Linux desktop and phone.
- **Lightweight Hosting:** Serves sites, dashboards and APIs locally or publicly over reverse tunneling with zero router configuration.
