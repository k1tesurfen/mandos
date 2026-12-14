use tauri::Emitter;
use tauri_plugin_updater::{Update, UpdaterExt};
use std::sync::Mutex;
use std::collections::HashMap;
use std::process::{Command, Stdio};
use std::io::{BufRead, BufReader};

const MANDOS_BIN: &str = "/usr/local/bin/mandos";
const PATH_ENV: &str = "/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin";

// Set the macOS Dock icon at runtime. Needed because `tauri dev` launches a bare
// debug binary (no .app bundle), so the configured bundle icon isn't applied and
// the Dock shows a generic executable icon. The PNG is compiled into the binary.
#[cfg(target_os = "macos")]
fn set_dock_icon() {
    use objc2::{AnyThread, MainThreadMarker};
    use objc2_app_kit::{NSApplication, NSImage};
    use objc2_foundation::NSData;

    // Must run on the main thread (where the Tauri setup hook executes).
    let Some(mtm) = MainThreadMarker::new() else { return };

    const LOGO: &[u8] = include_bytes!("../icons/128x128@2x.png");
    let data = NSData::with_bytes(LOGO);
    let Some(image) = NSImage::initWithData(NSImage::alloc(), &data) else { return };

    let app = NSApplication::sharedApplication(mtm);
    // SAFETY: standard AppKit call on the main thread with a valid NSImage.
    unsafe { app.setApplicationIconImage(Some(&image)) };
}

// ---------------------------------------------------------------------------
// Read-only queries (synchronous — mandos answers fast)
// ---------------------------------------------------------------------------

// Run `mandos <args…>` and parse its stdout as JSON (`client list --json`, `client
// import --dry-run --json`, `team list --json`). A non-zero exit returns stderr.
#[tauri::command]
fn run_json(args: Vec<String>) -> Result<serde_json::Value, String> {
    let output = Command::new(MANDOS_BIN)
        .args(&args)
        .env("PATH", PATH_ENV)
        .output()
        .map_err(|e| format!("mandos konnte nicht ausgeführt werden: {}", e))?;
    if !output.status.success() {
        return Err(String::from_utf8_lossy(&output.stderr).trim().to_string());
    }
    let stdout = String::from_utf8_lossy(&output.stdout);
    serde_json::from_str::<serde_json::Value>(&stdout)
        .map_err(|e| format!("Antwort von mandos ließ sich nicht lesen: {}", e))
}

// Like run_json, but for slow commands (`server scan`): runs off the main thread, so the
// window stays responsive, and passes every stderr line on as a `mandos-progress` event
// (and to the log) while it runs. Returns the parsed stdout; a non-zero exit returns
// the last stderr line.
#[tauri::command]
async fn run_json_progress(app: tauri::AppHandle, args: Vec<String>) -> Result<serde_json::Value, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let _ = app.emit("mandos-log", format!("$ mandos {}\n", args.join(" ")));
        let mut child = Command::new(MANDOS_BIN)
            .args(&args)
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .env("PATH", PATH_ENV)
            .spawn()
            .map_err(|e| format!("mandos konnte nicht ausgeführt werden: {}", e))?;
        let stderr = child.stderr.take();
        let a = app.clone();
        let err_h = std::thread::spawn(move || {
            let mut last = String::new();
            if let Some(err) = stderr {
                for line in BufReader::new(err).lines().map_while(Result::ok) {
                    let _ = a.emit("mandos-log", format!("{}\n", line));
                    let _ = a.emit("mandos-progress", line.clone());
                    if !line.trim().is_empty() {
                        last = line;
                    }
                }
            }
            last
        });
        let mut stdout = String::new();
        if let Some(mut out) = child.stdout.take() {
            use std::io::Read;
            let _ = out.read_to_string(&mut stdout);
        }
        let last = err_h.join().unwrap_or_default();
        let status = child.wait().map_err(|e| e.to_string())?;
        if !status.success() {
            return Err(last.trim().to_string());
        }
        serde_json::from_str::<serde_json::Value>(&stdout)
            .map_err(|e| format!("Antwort von mandos ließ sich nicht lesen: {}", e))
    })
    .await
    .map_err(|e| e.to_string())?
}

// Run `mandos <args…>` to completion and return its combined output (for short
// multi-step edits like a team entry save). A non-zero exit returns the output as error.
#[tauri::command]
fn run_sync(args: Vec<String>) -> Result<String, String> {
    let output = Command::new(MANDOS_BIN)
        .args(&args)
        .env("PATH", PATH_ENV)
        .output()
        .map_err(|e| format!("mandos konnte nicht ausgeführt werden: {}", e))?;
    let text = format!(
        "$ mandos {}\n{}{}",
        args.join(" "),
        String::from_utf8_lossy(&output.stdout),
        String::from_utf8_lossy(&output.stderr)
    );
    if output.status.success() { Ok(text) } else { Err(text) }
}

// All fields of one client as a JSON object (`mandos client get <name> --json`).
#[tauri::command]
fn get_client(name: String) -> Result<serde_json::Value, String> {
    let output = Command::new(MANDOS_BIN)
        .args(["client", "get", &name, "--json"])
        .env("PATH", PATH_ENV)
        .output()
        .map_err(|e| format!("mandos konnte nicht ausgeführt werden: {}", e))?;

    if !output.status.success() {
        return Err(String::from_utf8_lossy(&output.stderr).trim().to_string());
    }
    let stdout = String::from_utf8_lossy(&output.stdout);
    serde_json::from_str::<serde_json::Value>(&stdout)
        .map_err(|e| format!("Antwort von mandos ließ sich nicht lesen: {}", e))
}

// Resolved local/team/cloud config (`mandos config get …` + a stat for the team file).
#[derive(serde::Serialize)]
struct ConfigInfo {
    local: String,
    clients: String,     // the local client registry
    team_config: String, // the team file = import source
    team_status: String, // "ok" | "missing" | "none"
    cloud_base: String,
    mstudio_user: String,
    admin: bool,
}

fn mandos_get(key: &str) -> String {
    Command::new(MANDOS_BIN)
        .args(["config", "get", key])
        .env("PATH", PATH_ENV)
        .output()
        .ok()
        .filter(|o| o.status.success())
        .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
        .unwrap_or_default()
}

// A client's Drive PROJECT folder + whether it's currently reachable. (mandos knows only
// where a client lives on the Drive — what tools keep inside is their business.)
#[derive(serde::Serialize)]
struct CloudInfo {
    path: String,
    available: bool,
    // The Drive root (the project folder's parent) exists: Drive is mounted. With
    // available = false this means the project folder itself is missing (renamed?).
    base_available: bool,
}

#[tauri::command]
fn cloud_info(name: String) -> Result<CloudInfo, String> {
    // `cloud path` resolves the project folder (<cloud_base>/<cloud_folder|domain>); it
    // errors if the client is unknown or has neither field. `cloud available` exits 0
    // only when that folder actually exists (Drive mounted + folder present).
    let path_out = Command::new(MANDOS_BIN)
        .args(["cloud", "path", &name])
        .env("PATH", PATH_ENV)
        .output()
        .map_err(|e| format!("mandos konnte nicht ausgeführt werden: {}", e))?;
    if !path_out.status.success() {
        return Err(String::from_utf8_lossy(&path_out.stderr).trim().to_string());
    }
    let path = String::from_utf8_lossy(&path_out.stdout).trim().to_string();

    let available = Command::new(MANDOS_BIN)
        .args(["cloud", "available", &name])
        .env("PATH", PATH_ENV)
        .status()
        .map(|s| s.success())
        .unwrap_or(false);

    let base_available = std::path::Path::new(&path)
        .parent()
        .map(|p| p.is_dir())
        .unwrap_or(false);

    Ok(CloudInfo { path, available, base_available })
}

#[tauri::command]
fn get_config() -> Result<ConfigInfo, String> {
    let local = mandos_get("local");
    let clients = mandos_get("clients");
    let mstudio_user = mandos_get("mstudio-user");
    let admin = mandos_get("admin") == "yes";
    let team_config = mandos_get("team-config");
    let cloud_base = mandos_get("cloud-base");
    let team_status = if team_config.is_empty() {
        "none".to_string()
    } else if std::path::Path::new(&team_config).exists() {
        "ok".to_string()
    } else {
        "missing".to_string()
    };
    Ok(ConfigInfo { local, clients, team_config, team_status, cloud_base, mstudio_user, admin })
}

// ---------------------------------------------------------------------------
// Registry edits (synchronous — a set/unset loop with a text summary)
// ---------------------------------------------------------------------------

// Apply field changes to a client. Empty value → unset the (optional) key; a
// non-empty value → set it. `ssh` is required and never unset here (an empty wp_root
// means "not a WordPress site"). Returns a human-readable summary for the
// console; a set failure (e.g. Drive unmounted) aborts and is returned as an error.
#[tauri::command]
fn save_client(name: String, changes: HashMap<String, String>) -> Result<String, String> {
    let mut lines: Vec<String> = Vec::new();
    // Deterministic order so the console reads the same each time.
    let mut keys: Vec<&String> = changes.keys().collect();
    keys.sort();
    for key in keys {
        let val = &changes[key];
        if val.is_empty() {
            if key == "ssh" {
                return Err(format!("Feld „{}“ darf nicht leer sein.", key));
            }
            // Unset is best-effort: clearing an already-absent key is not an error.
            let out = Command::new(MANDOS_BIN)
                .args(["client", "unset", &name, key])
                .env("PATH", PATH_ENV)
                .output()
                .map_err(|e| format!("mandos unset {}: {}", key, e))?;
            if out.status.success() {
                lines.push(format!("  gelöscht: {}", key));
            } else {
                lines.push(format!("  (übersprungen: {})", key));
            }
        } else {
            let out = Command::new(MANDOS_BIN)
                .args(["client", "set", &name, key, val])
                .env("PATH", PATH_ENV)
                .output()
                .map_err(|e| format!("mandos set {}: {}", key, e))?;
            if !out.status.success() {
                return Err(String::from_utf8_lossy(&out.stderr).trim().to_string());
            }
            lines.push(format!("  {} = {}", key, val));
        }
    }
    if lines.is_empty() {
        return Ok("Keine Änderungen.".to_string());
    }
    Ok(format!("Gespeichert für „{}“:\n{}", name, lines.join("\n")))
}

// ---------------------------------------------------------------------------
// Streaming runner (for the commands that talk to a server / Drive)
// ---------------------------------------------------------------------------

// Run `mandos <args…>`, streaming stdout+stderr to the frontend as `mandos-log`
// events and emitting `mandos-finished` at the end. Used for add / remove /
// setup-key / ssh-test / cloud-check / config-init — anything with meaningful live
// output or a non-trivial runtime.
#[tauri::command]
fn run_mandos(app: tauri::AppHandle, args: Vec<String>) -> Result<(), String> {
    tauri::async_runtime::spawn(async move {
        let command_str = format!("mandos {}", args.join(" "));
        let _ = app.emit("mandos-log", format!("$ {}\n", command_str));

        let mut child = match Command::new(MANDOS_BIN)
            .args(&args)
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .env("PATH", PATH_ENV)
            .spawn()
        {
            Ok(c) => c,
            Err(e) => {
                let _ = app.emit("mandos-log", format!("Fehler: mandos konnte nicht gestartet werden: {}\n", e));
                let _ = app.emit("mandos-finished", None::<i32>);
                return;
            }
        };

        let stdout = child.stdout.take();
        let stderr = child.stderr.take();

        let a1 = app.clone();
        let out_h = std::thread::spawn(move || {
            if let Some(out) = stdout {
                for line in BufReader::new(out).lines().map_while(Result::ok) {
                    let _ = a1.emit("mandos-log", format!("{}\n", line));
                }
            }
        });
        let a2 = app.clone();
        let err_h = std::thread::spawn(move || {
            if let Some(err) = stderr {
                for line in BufReader::new(err).lines().map_while(Result::ok) {
                    let _ = a2.emit("mandos-log", format!("{}\n", line));
                }
            }
        });

        let _ = out_h.join();
        let _ = err_h.join();

        // The exit code goes with mandos-finished: the GUI judges the outcome from it
        // (plus the output) for the result card; None = no code (killed / wait failed).
        let code: Option<i32> = match child.wait() {
            Ok(s) if s.success() => {
                let _ = app.emit("mandos-log", "Befehl erfolgreich abgeschlossen.\n".to_string());
                Some(0)
            }
            Ok(s) => {
                let _ = app.emit("mandos-log", format!("Befehl mit Status beendet: {}\n", s));
                s.code()
            }
            Err(e) => {
                let _ = app.emit("mandos-log", format!("Fehler beim Warten auf den Prozess: {}\n", e));
                None
            }
        };

        let _ = app.emit("mandos-finished", code);
    });

    Ok(())
}

// ---------------------------------------------------------------------------
// Self-update (GitHub Releases, latest.json — see scripts/release.sh). The CLI lives in
// the app bundle (/usr/local/bin/mandos is a symlink into it), so it updates too.
// ---------------------------------------------------------------------------

#[derive(Default)]
struct UpdateState(Mutex<Option<Update>>);

#[derive(serde::Serialize)]
struct UpdateInfo {
    version: String,
    current: String,
}

// Looks for a newer release. Offline / dev build / no feed yet: None (never an error the
// user has to see).
#[tauri::command]
async fn check_update(app: tauri::AppHandle, state: tauri::State<'_, UpdateState>) -> Result<Option<UpdateInfo>, String> {
    if cfg!(debug_assertions) || std::env::var_os("MANDOS_NO_UPDATE").is_some() {
        return Ok(None);
    }
    let found = match app.updater().map_err(|e| e.to_string())?.check().await {
        Ok(u) => u,
        Err(_) => return Ok(None),
    };
    let info = found.as_ref().map(|u| UpdateInfo { version: u.version.clone(), current: u.current_version.clone() });
    *state.0.lock().unwrap_or_else(|e| e.into_inner()) = found;
    Ok(info)
}

// Downloads and installs the update found by check_update, then restarts the app.
#[tauri::command]
async fn install_update(app: tauri::AppHandle, state: tauri::State<'_, UpdateState>) -> Result<(), String> {
    let update = state.0.lock().unwrap_or_else(|e| e.into_inner()).take().ok_or("Gerade ist kein Update verfügbar.")?;
    update
        .download_and_install(|_, _| {}, || {})
        .await
        .map_err(|e| format!("Update fehlgeschlagen: {e}"))?;
    app.restart()
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_updater::Builder::new().build())
        .manage(UpdateState::default())
        .setup(|_app| {
            #[cfg(target_os = "macos")]
            set_dock_icon();
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            run_json,
            run_json_progress,
            run_sync,
            get_client,
            get_config,
            cloud_info,
            save_client,
            run_mandos,
            check_update,
            install_update
        ])
        .run(tauri::generate_context!())
        .expect("error while running tauri application");
}
