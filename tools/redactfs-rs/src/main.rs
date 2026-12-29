mod config;
mod fs_fuse;
mod office;
mod redactor;
mod telemetry;

use clap::{Parser, Subcommand};
use config::SandboxConfig;
use fs_fuse::{redact_document_bytes, RedactFs, RedactFsOptions, SandboxStats};
use fuser::MountOption;
use redactor::{term, RedactionEngine};
use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::thread;
use std::time::{Duration, Instant};
use telemetry::TelemetryReporter;

#[derive(Parser)]
#[command(
    name = "astrorder-redactfs",
    version,
    about = "High-performance Rust FUSE selective document redaction sandbox (txt/md/csv/log/Office) for Astrorder"
)]
struct Cli {
    #[command(subcommand)]
    command: Commands,
}

#[derive(Subcommand)]
enum Commands {
    /// Mount a live FUSE redacted view of `--source` onto `--mountpoint`
    Mount {
        /// Original host directory to project
        #[arg(long)]
        source: PathBuf,
        /// Empty mountpoint directory for the redacted FUSE view
        #[arg(long)]
        mountpoint: PathBuf,
        /// Optional Astrorder redaction config JSON file (hot-reloaded automatically on change!)
        #[arg(long)]
        config: Option<PathBuf>,
        /// Extra custom sensitive terms (repeatable, e.g. --term 郭路伟 --term 星辰科技)
        #[arg(long = "term")]
        terms: Vec<String>,
        /// Maximum target document size in MiB (larger files pass through)
        #[arg(long)]
        max_mb: Option<u64>,
        /// Optional Astrorder API base URL (e.g. http://127.0.0.1:30001) or ASTRORDER_API_URL env
        #[arg(long)]
        api_url: Option<String>,
        /// Optional workspace label reported in redaction statistics
        #[arg(long, default_value = "")]
        workspace_label: String,
        /// Optional agent name reported in redaction statistics
        #[arg(long, default_value = "文档沙箱")]
        agent_name: String,
        /// Optional path to write JSON redaction statistics on unmount
        #[arg(long)]
        stats_out: Option<PathBuf>,
    },

    /// Run a command inside a bubblewrap Mount Namespace where `--source` is transparently
    /// overlaid with the redacted FUSE view (zero host mutation, zero absolute-path escape!)
    Exec {
        /// Original workspace directory to protect transparently inside the child namespace
        #[arg(long)]
        source: PathBuf,
        /// Optional Astrorder redaction config JSON file (hot-reloaded automatically on change!)
        #[arg(long)]
        config: Option<PathBuf>,
        /// Extra custom sensitive terms (repeatable)
        #[arg(long = "term")]
        terms: Vec<String>,
        /// Maximum target document size in MiB
        #[arg(long)]
        max_mb: Option<u64>,
        /// Optional Astrorder API base URL (or ASTRORDER_API_URL env)
        #[arg(long)]
        api_url: Option<String>,
        /// Optional workspace label reported in redaction statistics
        #[arg(long, default_value = "")]
        workspace_label: String,
        /// Optional agent name reported in redaction statistics
        #[arg(long, default_value = "文档沙箱")]
        agent_name: String,
        /// Optional path to write JSON redaction statistics after exit
        #[arg(long)]
        stats_out: Option<PathBuf>,
        /// Print compact JSON redaction stats summary to stderr on exit
        #[arg(long)]
        print_stats: bool,
        /// Command and arguments to execute inside the redacted sandbox
        #[arg(required = true, trailing_var_arg = true, allow_hyphen_values = true)]
        cmd: Vec<String>,
    },

    /// Redact a single document (txt/md/csv/log/docx/xlsx/pptx) directly and print timing + hits
    RedactFile {
        #[arg(long)]
        input: PathBuf,
        #[arg(long)]
        output: PathBuf,
        #[arg(long)]
        config: Option<PathBuf>,
        #[arg(long = "term")]
        terms: Vec<String>,
    },
}

fn load_config(
    config_path: Option<&Path>,
    extra_terms: &[String],
    max_mb: Option<u64>,
) -> Result<SandboxConfig, String> {
    let mut cfg = match config_path {
        Some(p) => SandboxConfig::load_from_path(p)?,
        None => SandboxConfig::default(),
    };
    for t in extra_terms {
        let trimmed = t.trim();
        if !trimmed.is_empty() {
            cfg.custom_terms.push(term(trimmed, "custom"));
        }
    }
    if let Some(mb) = max_mb {
        if mb > 0 {
            cfg.max_file_bytes = mb * 1024 * 1024;
        }
    }
    Ok(cfg)
}

fn resolve_api_url(cli_url: Option<String>) -> Option<String> {
    cli_url
        .filter(|s| !s.trim().is_empty())
        .or_else(|| env::var("ASTRORDER_API_URL").ok().filter(|s| !s.trim().is_empty()))
}

fn resolve_api_token() -> Option<String> {
    env::var("ASTRORDER_API_TOKEN")
        .ok()
        .filter(|s| !s.trim().is_empty())
}

fn write_stats(stats: &SandboxStats, stats_out: Option<&Path>, print_stderr: bool) {
    if let Some(path) = stats_out {
        if let Ok(json) = serde_json::to_string_pretty(stats) {
            let _ = fs::write(path, json);
        }
    }
    if print_stderr {
        if let Ok(json) = serde_json::to_string(stats) {
            eprintln!("[astrorder-redactfs] stats={}", json);
        }
    }
}

fn wait_for_mount_ready(mountpoint: &Path, timeout: Duration) -> bool {
    let deadline = Instant::now() + timeout;
    while Instant::now() < deadline {
        if fs::read_dir(mountpoint).is_ok() {
            return true;
        }
        thread::sleep(Duration::from_millis(15));
    }
    false
}

fn main() -> ExitCode {
    let cli = Cli::parse();

    match cli.command {
        Commands::RedactFile {
            input,
            output,
            config,
            terms,
        } => {
            let cfg = match load_config(config.as_deref(), &terms, None) {
                Ok(c) => c,
                Err(e) => {
                    eprintln!("error: {}", e);
                    return ExitCode::from(2);
                }
            };
            let engine = RedactionEngine::new(cfg);
            let started = Instant::now();
            let raw = match fs::read(&input) {
                Ok(b) => b,
                Err(e) => {
                    eprintln!("error reading {}: {}", input.display(), e);
                    return ExitCode::from(1);
                }
            };
            let ext = input
                .extension()
                .and_then(|s| s.to_str())
                .unwrap_or("txt");
            let (out_bytes, hits) = redact_document_bytes(ext, &raw, &engine);
            if let Err(e) = fs::write(&output, &out_bytes) {
                eprintln!("error writing {}: {}", output.display(), e);
                return ExitCode::from(1);
            }
            let elapsed_us = started.elapsed().as_micros();
            let total_hits: usize = hits.iter().map(|h| h.count).sum();
            let report = serde_json::json!({
                "ok": true,
                "input": input,
                "output": output,
                "input_bytes": raw.len(),
                "output_bytes": out_bytes.len(),
                "elapsed_us": elapsed_us,
                "total_hits": total_hits,
                "hits": hits,
            });
            println!("{}", serde_json::to_string_pretty(&report).unwrap());
            ExitCode::SUCCESS
        }

        Commands::Mount {
            source,
            mountpoint,
            config,
            terms,
            max_mb,
            api_url,
            workspace_label,
            agent_name,
            stats_out,
        } => {
            let abs_source = match fs::canonicalize(&source) {
                Ok(p) => p,
                Err(e) => {
                    eprintln!("error resolving source {}: {}", source.display(), e);
                    return ExitCode::from(2);
                }
            };
            if let Err(e) = fs::create_dir_all(&mountpoint) {
                eprintln!("error creating mountpoint {}: {}", mountpoint.display(), e);
                return ExitCode::from(2);
            }
            let cfg = match load_config(config.as_deref(), &terms, max_mb) {
                Ok(c) => c,
                Err(e) => {
                    eprintln!("error: {}", e);
                    return ExitCode::from(2);
                }
            };
            let telemetry = Arc::new(TelemetryReporter::new(
                resolve_api_url(api_url),
                resolve_api_token(),
            ));
            let filesystem = RedactFs::new(
                abs_source.clone(),
                cfg,
                RedactFsOptions {
                    config_path: config,
                    extra_terms: terms,
                    max_mb_override: max_mb,
                    workspace_label,
                    agent_name,
                    telemetry: Arc::clone(&telemetry),
                },
            );
            let stats_handle = filesystem.stats_handle();

            let options = vec![
                MountOption::FSName("astrorder-redactfs".to_string()),
                MountOption::Subtype("redactfs".to_string()),
                MountOption::DefaultPermissions,
            ];

            let session = match fuser::spawn_mount2(filesystem, &mountpoint, &options) {
                Ok(s) => s,
                Err(e) => {
                    eprintln!("error mounting FUSE at {}: {}", mountpoint.display(), e);
                    return ExitCode::from(1);
                }
            };

            let stop = Arc::new(AtomicBool::new(false));
            let stop_flag = Arc::clone(&stop);
            let _ = ctrlc::set_handler(move || {
                stop_flag.store(true, Ordering::SeqCst);
            });

            eprintln!(
                "[astrorder-redactfs] mounted {} -> {} (Ctrl+C to unmount)",
                abs_source.display(),
                mountpoint.display()
            );
            while !stop.load(Ordering::SeqCst) {
                thread::sleep(Duration::from_millis(100));
            }
            drop(session);

            let snapshot = stats_handle.lock().unwrap().clone();
            write_stats(&snapshot, stats_out.as_deref(), true);
            ExitCode::SUCCESS
        }

        Commands::Exec {
            source,
            config,
            terms,
            max_mb,
            api_url,
            workspace_label,
            agent_name,
            stats_out,
            print_stats,
            cmd,
        } => {
            let abs_source = match fs::canonicalize(&source) {
                Ok(p) => p,
                Err(e) => {
                    eprintln!("error resolving source {}: {}", source.display(), e);
                    return ExitCode::from(2);
                }
            };
            let cfg = match load_config(config.as_deref(), &terms, max_mb) {
                Ok(c) => c,
                Err(e) => {
                    eprintln!("error: {}", e);
                    return ExitCode::from(2);
                }
            };
            let telemetry = Arc::new(TelemetryReporter::new(
                resolve_api_url(api_url),
                resolve_api_token(),
            ));
            let filesystem = RedactFs::new(
                abs_source.clone(),
                cfg,
                RedactFsOptions {
                    config_path: config,
                    extra_terms: terms,
                    max_mb_override: max_mb,
                    workspace_label,
                    agent_name,
                    telemetry: Arc::clone(&telemetry),
                },
            );
            let stats_handle = filesystem.stats_handle();

            let tmp_mount_dir = match tempfile::Builder::new()
                .prefix("astrorder-redactfs-")
                .tempdir()
            {
                Ok(d) => d,
                Err(e) => {
                    eprintln!("error creating temporary mountpoint: {}", e);
                    return ExitCode::from(1);
                }
            };

            let options = vec![
                MountOption::FSName("astrorder-redactfs".to_string()),
                MountOption::Subtype("redactfs".to_string()),
                MountOption::DefaultPermissions,
            ];

            let session = match fuser::spawn_mount2(filesystem, tmp_mount_dir.path(), &options) {
                Ok(s) => s,
                Err(e) => {
                    eprintln!(
                        "error mounting FUSE at {}: {}",
                        tmp_mount_dir.path().display(),
                        e
                    );
                    return ExitCode::from(1);
                }
            };

            let _ = wait_for_mount_ready(tmp_mount_dir.path(), Duration::from_secs(2));

            let mut bwrap = Command::new("bwrap");
            bwrap
                .arg("--bind")
                .arg("/")
                .arg("/")
                .arg("--dev")
                .arg("/dev")
                .arg("--proc")
                .arg("/proc")
                .arg("--bind")
                .arg(tmp_mount_dir.path())
                .arg(&abs_source)
                .arg("--chdir")
                .arg(&abs_source)
                .arg("--die-with-parent")
                .arg("--")
                .args(&cmd);

            let exit_code = match bwrap.status() {
                Ok(status) => status.code().unwrap_or(1) as u8,
                Err(e) => {
                    eprintln!("error spawning bwrap: {}", e);
                    127
                }
            };

            drop(session);
            let _ = tmp_mount_dir.close();

            let snapshot = stats_handle.lock().unwrap().clone();
            write_stats(&snapshot, stats_out.as_deref(), print_stats);
            ExitCode::from(exit_code)
        }
    }
}
