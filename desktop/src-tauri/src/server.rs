//! 拉起并监管管理服务（junction serve，用户身份）：只监听 127.0.0.1 的随机端口，用随机 token 认证。

use std::fs::{File, OpenOptions};
use std::io::Read;
use std::net::TcpListener;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;
use std::thread::sleep;
use std::time::{Duration, Instant};

use serde::Deserialize;

/// 与 native / docker 相同的数据目录结构（数据库、内核配置、订阅缓存）。
pub fn data_dir() -> PathBuf {
    let home = std::env::var_os("HOME")
        .map(PathBuf::from)
        .unwrap_or_default();
    home.join("Library/Application Support/Junction")
}

#[derive(Clone)]
pub struct Backend {
    pub port: u16,
    pub token: String,
}

#[derive(Deserialize, Default, Clone)]
#[serde(rename_all = "camelCase")]
pub struct DesktopStatus {
    pub tun: bool,
    pub pending: bool,
    pub system_proxy: bool,
    pub system_proxy_port: u16,
}

impl Backend {
    fn url(&self, path: &str) -> String {
        format!("http://127.0.0.1:{}{}", self.port, path)
    }

    /// 窗口打开这个地址：用 token 换一个会话，再跳到管理页面。
    pub fn session_url(&self) -> String {
        self.url(&format!("/api/desktop/session?token={}", self.token))
    }

    fn agent(timeout: Duration) -> ureq::Agent {
        ureq::AgentBuilder::new().timeout(timeout).build()
    }

    fn get_json<T: for<'de> Deserialize<'de>>(&self, path: &str) -> Result<T, String> {
        Self::agent(Duration::from_secs(5))
            .get(&self.url(path))
            .set("Authorization", &format!("Bearer {}", self.token))
            .call()
            .map_err(api_error)?
            .into_json()
            .map_err(|e| format!("管理服务的应答无法解析：{e}"))
    }

    pub fn status(&self) -> Result<DesktopStatus, String> {
        self.get_json("/api/desktop")
    }

    pub fn kernel_running(&self) -> Result<bool, String> {
        let v: serde_json::Value = self.get_json("/api/kernel")?;
        Ok(v["running"].as_bool().unwrap_or(false))
    }

    /// 应用配置要等内核校验和热加载，给足时间。
    pub fn send(
        &self,
        method: &str,
        path: &str,
        body: Option<serde_json::Value>,
    ) -> Result<(), String> {
        let req = Self::agent(Duration::from_secs(120))
            .request(method, &self.url(path))
            .set("Authorization", &format!("Bearer {}", self.token));
        match body {
            Some(b) => req.send_json(b),
            None => req.call(),
        }
        .map(|_| ())
        .map_err(api_error)
    }

    fn ready(&self) -> bool {
        Self::agent(Duration::from_secs(2))
            .get(&self.url("/"))
            .call()
            .is_ok()
    }
}

fn api_error(e: ureq::Error) -> String {
    match e {
        ureq::Error::Status(code, resp) => resp
            .into_json::<serde_json::Value>()
            .ok()
            .and_then(|v| v["message"].as_str().map(String::from))
            .unwrap_or_else(|| format!("管理服务返回错误（HTTP {code}）")),
        e => format!("连不上管理服务：{e}"),
    }
}

pub struct Server {
    pub backend: Backend,
    bin_dir: PathBuf,
    env: Vec<(String, String)>,
    child: Mutex<Option<Child>>,
    quitting: AtomicBool,
}

impl Server {
    /// 选端口、生成 token，并运行一次 junction init（首次建库、写初始配置；之后重复执行无副作用）。
    pub fn prepare(bin_dir: &Path) -> Result<Server, String> {
        let dir = data_dir();
        std::fs::create_dir_all(&dir).map_err(|e| format!("创建数据目录：{e}"))?;
        let port = TcpListener::bind(("127.0.0.1", 0))
            .and_then(|l| l.local_addr())
            .map_err(|e| format!("找不到空闲端口：{e}"))?
            .port();
        let backend = Backend {
            port,
            token: random_token()?,
        };
        let env = vec![
            ("LISTEN_ADDR".into(), format!("127.0.0.1:{port}")),
            ("DATA_DIR".into(), dir.to_string_lossy().into_owned()),
            ("CONTROLLER".into(), "helper".into()),
            ("DESKTOP".into(), "true".into()),
            ("DESKTOP_TOKEN".into(), backend.token.clone()),
            (
                "MIHOMO_BIN".into(),
                bin_dir.join("mihomo").to_string_lossy().into_owned(),
            ),
        ];
        let s = Server {
            backend,
            bin_dir: bin_dir.to_path_buf(),
            env,
            child: Mutex::new(None),
            quitting: AtomicBool::new(false),
        };
        let out = s
            .command("init")
            .output()
            .map_err(|e| format!("运行 junction init：{e}"))?;
        if !out.status.success() {
            return Err(format!(
                "初始化失败：{}",
                String::from_utf8_lossy(&out.stderr).trim()
            ));
        }
        Ok(s)
    }

    fn command(&self, sub: &str) -> Command {
        let mut c = Command::new(self.bin_dir.join("junction"));
        c.arg(sub)
            .envs(self.env.iter().map(|(k, v)| (k, v)))
            .stdin(Stdio::null());
        c
    }

    pub fn log_path() -> PathBuf {
        data_dir().join("junction.log")
    }

    pub fn spawn(&self) -> Result<(), String> {
        let log = OpenOptions::new()
            .create(true)
            .append(true)
            .open(Self::log_path())
            .map_err(|e| format!("打开日志：{e}"))?;
        let err = log.try_clone().map_err(|e| e.to_string())?;
        let child = self
            .command("serve")
            .stdout(log)
            .stderr(err)
            .spawn()
            .map_err(|e| format!("启动管理服务：{e}"))?;
        *self.child.lock().unwrap() = Some(child);
        Ok(())
    }

    pub fn wait_ready(&self, timeout: Duration) -> bool {
        let deadline = Instant::now() + timeout;
        while Instant::now() < deadline {
            if self.backend.ready() {
                return true;
            }
            if self.exited() {
                return false;
            }
            sleep(Duration::from_millis(200));
        }
        false
    }

    fn exited(&self) -> bool {
        match self.child.lock().unwrap().as_mut() {
            Some(c) => !matches!(c.try_wait(), Ok(None)),
            None => true,
        }
    }

    /// 管理服务意外退出时重新拉起；一分钟内连续退出 5 次就停下，交给 on_give_up。
    /// 每次重新拉起后会话都失效了，on_restarted 负责让窗口重新换会话。
    pub fn supervise(&self, on_restarted: impl Fn(), on_give_up: impl Fn()) {
        let mut recent: Vec<Instant> = Vec::new();
        loop {
            sleep(Duration::from_millis(500));
            if self.quitting.load(Ordering::SeqCst) {
                return;
            }
            if !self.exited() {
                continue;
            }
            let now = Instant::now();
            recent.retain(|t| now.duration_since(*t) < Duration::from_secs(60));
            recent.push(now);
            if recent.len() > 5 || self.spawn().is_err() {
                on_give_up();
                return;
            }
            if self.wait_ready(Duration::from_secs(30)) {
                on_restarted();
            }
        }
    }

    /// 已经走过 stop()（托盘退出、卸载、放弃重拉时）。
    pub fn stopping(&self) -> bool {
        self.quitting.load(Ordering::SeqCst)
    }

    /// 结束管理服务（先 SIGTERM，等它把请求做完，5 秒后强制结束）。
    pub fn stop(&self) {
        self.quitting.store(true, Ordering::SeqCst);
        let mut guard = self.child.lock().unwrap();
        let Some(child) = guard.as_mut() else { return };
        unsafe { libc::kill(child.id() as i32, libc::SIGTERM) };
        let deadline = Instant::now() + Duration::from_secs(5);
        while Instant::now() < deadline {
            if !matches!(child.try_wait(), Ok(None)) {
                return;
            }
            sleep(Duration::from_millis(100));
        }
        let _ = child.kill();
        let _ = child.wait();
    }
}

fn random_token() -> Result<String, String> {
    let mut b = [0u8; 32];
    File::open("/dev/urandom")
        .and_then(|mut f| f.read_exact(&mut b))
        .map_err(|e| format!("生成 token：{e}"))?;
    Ok(b.iter().map(|x| format!("{x:02x}")).collect())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn token_is_long_and_random() {
        let a = random_token().unwrap();
        assert_eq!(a.len(), 64);
        assert_ne!(a, random_token().unwrap());
    }

    #[test]
    fn session_url_carries_token() {
        let b = Backend {
            port: 43210,
            token: "abc".into(),
        };
        assert_eq!(
            b.session_url(),
            "http://127.0.0.1:43210/api/desktop/session?token=abc"
        );
    }

    #[test]
    fn status_json() {
        let s: DesktopStatus = serde_json::from_str(
            r#"{"tun":true,"pending":false,"systemProxy":true,"systemProxyPort":7890}"#,
        )
        .unwrap();
        assert!(s.tun && s.system_proxy && !s.pending);
        assert_eq!(s.system_proxy_port, 7890);
    }
}
