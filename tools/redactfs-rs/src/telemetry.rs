use crate::redactor::HitRecord;
use serde::Serialize;
use std::collections::HashMap;
use std::io::{Read, Write};
use std::net::{TcpStream, ToSocketAddrs};
use std::sync::mpsc::{self, SyncSender};
use std::thread::{self, JoinHandle};
use std::time::Duration;

#[derive(Debug, Clone, Serialize)]
pub struct TelemetryEvent {
    pub agent_id: String,
    pub agent_name: String,
    pub channel: String,
    pub kind: String,
    pub url: String,
    pub domain: String,
    pub title: String,
    pub hit_count: usize,
    pub unique_values: usize,
    pub categories: HashMap<String, usize>,
    pub items: Vec<HitRecord>,
}

/// Non-blocking localhost HTTP/1.1 telemetry reporter to Astrorder's
/// `POST /api/v1/browser/redaction/events` endpoint. Zero external crate dependencies.
pub struct TelemetryReporter {
    tx: Option<SyncSender<TelemetryEvent>>,
    worker: Option<JoinHandle<()>>,
}

impl TelemetryReporter {
    pub fn disabled() -> Self {
        Self {
            tx: None,
            worker: None,
        }
    }

    pub fn new(api_url: Option<String>, api_token: Option<String>) -> Self {
        let Some(raw_url) = api_url.map(|s| s.trim().trim_end_matches('/').to_string()) else {
            return Self::disabled();
        };
        if raw_url.is_empty() {
            return Self::disabled();
        }
        let Some((host, port, base_path)) = parse_http_url(&raw_url) else {
            return Self::disabled();
        };
        let origin = format!("http://{}:{}", host, port);
        let token = api_token.unwrap_or_default().trim().to_string();
        let endpoint = format!("{}/api/v1/browser/redaction/events", base_path);

        let (tx, rx) = mpsc::sync_channel::<TelemetryEvent>(128);
        let worker = thread::spawn(move || {
            while let Ok(ev) = rx.recv() {
                let _ = post_json_http11(&host, port, &endpoint, &origin, &token, &ev);
            }
        });

        Self {
            tx: Some(tx),
            worker: Some(worker),
        }
    }

    /// Fire-and-forget enqueue: never blocks FUSE I/O threads.
    pub fn report(&self, ev: TelemetryEvent) {
        if let Some(tx) = &self.tx {
            let _ = tx.try_send(ev);
        }
    }
}

impl Drop for TelemetryReporter {
    fn drop(&mut self) {
        self.tx.take();
        if let Some(handle) = self.worker.take() {
            let _ = handle.join();
        }
    }
}

fn parse_http_url(raw: &str) -> Option<(String, u16, String)> {
    let rest = raw.strip_prefix("http://")?;
    let (host_port, path_part) = match rest.find('/') {
        Some(idx) => (&rest[..idx], &rest[idx..]),
        None => (rest, ""),
    };
    let (host, port) = match host_port.rsplit_once(':') {
        Some((h, p)) => (h.to_string(), p.parse::<u16>().ok()?),
        None => (host_port.to_string(), 80u16),
    };
    if host.is_empty() {
        return None;
    }
    let clean_base = path_part.trim_end_matches('/').to_string();
    Some((host, port, clean_base))
}

fn post_json_http11<T: Serialize>(
    host: &str,
    port: u16,
    path: &str,
    origin: &str,
    token: &str,
    payload: &T,
) -> Result<(), String> {
    let body = serde_json::to_vec(payload).map_err(|e| e.to_string())?;
    let addr = format!("{}:{}", host, port)
        .to_socket_addrs()
        .map_err(|e| e.to_string())?
        .next()
        .ok_or_else(|| "cannot resolve host".to_string())?;

    let mut stream =
        TcpStream::connect_timeout(&addr, Duration::from_millis(1200)).map_err(|e| e.to_string())?;
    let _ = stream.set_write_timeout(Some(Duration::from_millis(1500)));
    let _ = stream.set_read_timeout(Some(Duration::from_millis(1500)));

    let mut req = format!(
        "POST {} HTTP/1.1\r\nHost: {}:{}\r\nOrigin: {}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n",
        path,
        host,
        port,
        origin,
        body.len()
    );
    if !token.is_empty() {
        req.push_str(&format!("Authorization: Bearer {}\r\n", token));
    }
    req.push_str("\r\n");

    stream.write_all(req.as_bytes()).map_err(|e| e.to_string())?;
    stream.write_all(&body).map_err(|e| e.to_string())?;
    let _ = stream.flush();

    let mut sink = [0u8; 256];
    let _ = stream.read(&mut sink);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::net::TcpListener;

    #[test]
    fn telemetry_posts_json_to_local_http_server() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        let server = thread::spawn(move || {
            let (mut sock, _) = listener.accept().unwrap();
            let _ = sock.set_read_timeout(Some(Duration::from_secs(2)));
            let mut buf = vec![0u8; 4096];
            let n = sock.read(&mut buf).unwrap();
            let _ = sock.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 11\r\n\r\n{\"ok\":true}");
            String::from_utf8_lossy(&buf[..n]).to_string()
        });

        let reporter = TelemetryReporter::new(
            Some(format!("http://127.0.0.1:{}", port)),
            Some("secret-tok".to_string()),
        );
        reporter.report(TelemetryEvent {
            agent_id: "redactfs".to_string(),
            agent_name: "文档沙箱".to_string(),
            channel: "file.sandbox".to_string(),
            kind: "office".to_string(),
            url: "file:///tmp/demo/contract.docx".to_string(),
            domain: "demo".to_string(),
            title: "contract.docx".to_string(),
            hit_count: 3,
            unique_values: 2,
            categories: HashMap::from([("人员姓名".to_string(), 3)]),
            items: Vec::new(),
        });
        drop(reporter);

        let raw_req = server.join().unwrap();
        assert!(raw_req.starts_with("POST /api/v1/browser/redaction/events HTTP/1.1"));
        assert!(raw_req.contains("Authorization: Bearer secret-tok"));
        assert!(raw_req.contains("\"channel\":\"file.sandbox\""));
        assert!(raw_req.contains("contract.docx"));
    }
}
