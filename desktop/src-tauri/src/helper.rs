//! 与 root helper 打交道：检查已安装的版本，必要时经管理员授权安装或卸载。
//! 内核和系统代理的日常操作都经管理服务（junction serve）转给 helper，壳只在这里直接连它。

use std::io::{BufRead, BufReader, Write};
use std::os::unix::net::UnixStream;
use std::path::Path;
use std::process::Command;
use std::thread::sleep;
use std::time::{Duration, Instant};

use sha2::{Digest, Sha256};

pub const SOCKET: &str = "/var/run/com.jinglu99.junction.helper.sock";

fn call(op: &str) -> Result<serde_json::Value, String> {
    let mut s = UnixStream::connect(SOCKET).map_err(|e| format!("helper 没有运行：{e}"))?;
    s.set_read_timeout(Some(Duration::from_secs(10))).ok();
    s.write_all(serde_json::json!({ "op": op }).to_string().as_bytes())
        .and_then(|_| s.write_all(b"\n"))
        .map_err(|e| format!("发送请求给 helper：{e}"))?;
    let mut line = String::new();
    BufReader::new(&s)
        .read_line(&mut line)
        .map_err(|e| format!("读取 helper 的应答：{e}"))?;
    let v: serde_json::Value =
        serde_json::from_str(&line).map_err(|e| format!("helper 的应答无法解析：{e}"))?;
    match v.get("error").and_then(|e| e.as_str()) {
        Some(err) if !err.is_empty() => Err(err.to_string()),
        _ => Ok(v),
    }
}

pub fn reachable() -> bool {
    call("status").is_ok()
}

/// 管理服务起不来时的兜底：直接让 helper 关系统代理、停内核，免得退出 App 后流量还被接管。
pub fn shutdown() -> Result<(), String> {
    let proxy = call("proxy-off");
    let stop = call("stop");
    proxy.and(stop).map(|_| ())
}

pub fn file_sha256(p: &Path) -> Result<String, String> {
    let data = std::fs::read(p).map_err(|e| format!("读取 {}：{e}", p.display()))?;
    Ok(Sha256::digest(&data)
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect())
}

/// 已安装的 helper 和内核是不是 App 里带的这一份（App 升级后不一致就要重新安装）。
pub fn up_to_date(bin_dir: &Path) -> bool {
    let Ok(v) = call("hashes") else { return false };
    same_hashes(&v, bin_dir)
}

fn same_hashes(v: &serde_json::Value, bin_dir: &Path) -> bool {
    ["junction", "mihomo"].iter().all(|name| {
        let installed = v
            .pointer(&format!("/hashes/{name}"))
            .and_then(|x| x.as_str());
        matches!((installed, file_sha256(&bin_dir.join(name))), (Some(a), Ok(b)) if a == b)
    })
}

/// 弹出管理员密码框，以 root 安装（或升级）helper，然后等它的 socket 就绪。
pub fn install(bin_dir: &Path, user_dir: &Path) -> Result<(), String> {
    let uid = unsafe { libc::getuid() };
    let junction = bin_dir.join("junction");
    run_admin(
        &[
            junction.to_string_lossy().as_ref(),
            "helper",
            "install",
            "--from",
            &bin_dir.to_string_lossy(),
            "--uid",
            &uid.to_string(),
            "--user-dir",
            &user_dir.to_string_lossy(),
        ],
        "Junction 要安装系统组件：以管理员身份运行代理内核并设置系统代理。",
    )?;
    let deadline = Instant::now() + Duration::from_secs(15);
    while Instant::now() < deadline {
        if reachable() {
            return Ok(());
        }
        sleep(Duration::from_millis(300));
    }
    Err("helper 装好了但没有启动，日志见 /Library/Application Support/Junction/helper.log".into())
}

/// 卸载 helper：关闭系统代理、停掉内核、删除守护进程和 root 目录。
pub fn uninstall(bin_dir: &Path) -> Result<(), String> {
    let junction = bin_dir.join("junction");
    run_admin(
        &[junction.to_string_lossy().as_ref(), "helper", "uninstall"],
        "Junction 要卸载系统组件：停止代理内核并恢复系统代理设置。",
    )
}

// 参数经 argv 交给 AppleScript，再逐个用 quoted form 拼成命令，路径里的空格、引号不会被当成 shell 语法。
const ADMIN_SCRIPT: &str = r#"on run argv
  set prompt to item 1 of argv
  set cmd to ""
  repeat with i from 2 to count of argv
    set cmd to cmd & quoted form of (item i of argv) & " "
  end repeat
  do shell script cmd with prompt prompt with administrator privileges
end run"#;

fn run_admin(args: &[&str], prompt: &str) -> Result<(), String> {
    let out = Command::new("/usr/bin/osascript")
        .arg("-e")
        .arg(ADMIN_SCRIPT)
        .arg(prompt)
        .args(args)
        .output()
        .map_err(|e| format!("无法请求管理员权限：{e}"))?;
    if out.status.success() {
        return Ok(());
    }
    let msg = String::from_utf8_lossy(&out.stderr).trim().to_string();
    if msg.contains("-128") {
        return Err("已取消".into());
    }
    Err(msg)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn compares_installed_hashes_with_bundle() {
        let dir = std::env::temp_dir().join(format!("junction-helper-test-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(dir.join("junction"), b"j").unwrap();
        std::fs::write(dir.join("mihomo"), b"m").unwrap();
        let j = file_sha256(&dir.join("junction")).unwrap();
        let m = file_sha256(&dir.join("mihomo")).unwrap();
        assert_eq!(j.len(), 64);
        let same = serde_json::json!({ "hashes": { "junction": j, "mihomo": m } });
        assert!(same_hashes(&same, &dir));
        let other = serde_json::json!({ "hashes": { "junction": j, "mihomo": "00" } });
        assert!(!same_hashes(&other, &dir));
        assert!(!same_hashes(&serde_json::json!({}), &dir));
        std::fs::remove_file(dir.join("mihomo")).unwrap();
        assert!(!same_hashes(&same, &dir));
        std::fs::remove_dir_all(&dir).unwrap();
    }
}
