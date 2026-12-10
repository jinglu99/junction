// 菜单栏 App：拉起管理服务、确保 helper 已安装，托盘提供 TUN / 系统代理开关，窗口就是管理页面。
mod helper;
mod server;
mod update;

use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;

use serde_json::json;
use tauri::image::Image;
use tauri::menu::{CheckMenuItem, Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::TrayIconBuilder;
use tauri::{AppHandle, Manager, RunEvent, WebviewUrl, WebviewWindowBuilder, WindowEvent, Wry};
use tauri_plugin_autostart::{MacosLauncher, ManagerExt};
use tauri_plugin_dialog::{DialogExt, MessageDialogButtons, MessageDialogKind};

use server::Server;

struct Items {
    status: MenuItem<Wry>,
    tun: CheckMenuItem<Wry>,
    proxy: CheckMenuItem<Wry>,
    autostart: CheckMenuItem<Wry>,
}

struct Shell {
    server: Arc<Server>,
    bin_dir: PathBuf,
    items: Items,
}

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_autostart::init(
            MacosLauncher::LaunchAgent,
            Some(vec!["--autostart"]),
        ))
        .plugin(tauri_plugin_dialog::init())
        .setup(|app| {
            #[cfg(target_os = "macos")]
            app.set_activation_policy(tauri::ActivationPolicy::Accessory);
            let items = build_tray(app.handle())?;
            let handle = app.handle().clone();
            std::thread::spawn(move || start(handle, items));
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("启动 Junction 失败")
        .run(|app, event| match event {
            // 关掉窗口只是隐藏，App 继续在菜单栏运行；只有“退出 Junction”才真正退出
            RunEvent::ExitRequested {
                code: None, api, ..
            } => api.prevent_exit(),
            // 已在运行时再从“应用程序”或 Spotlight 打开，系统不会再起一个进程，只发这个事件
            #[cfg(target_os = "macos")]
            RunEvent::Reopen { .. } => {
                let app = app.clone();
                std::thread::spawn(move || open_window(&app));
            }
            // Cmd+Q 走系统的 terminate:，不经过 ExitRequested，只能在这里补上关代理、停内核
            RunEvent::Exit => {
                if let Some(shell) = app.try_state::<Shell>() {
                    if !shell.server.stopping() {
                        close_proxy(&shell).ok();
                        shell.server.stop();
                    }
                }
            }
            _ => {}
        });
}

fn build_tray(app: &AppHandle) -> tauri::Result<Items> {
    let items = Items {
        status: MenuItem::with_id(app, "status", "正在启动…", false, None::<&str>)?,
        tun: CheckMenuItem::with_id(app, "tun", "TUN 模式", false, false, None::<&str>)?,
        proxy: CheckMenuItem::with_id(app, "proxy", "系统代理", false, false, None::<&str>)?,
        autostart: CheckMenuItem::with_id(
            app,
            "autostart",
            "登录时自动启动",
            true,
            app.autolaunch().is_enabled().unwrap_or(false),
            None::<&str>,
        )?,
    };
    let sep = || PredefinedMenuItem::separator(app);
    let menu = Menu::with_items(
        app,
        &[
            &items.status,
            &sep()?,
            &items.tun,
            &items.proxy,
            &sep()?,
            &MenuItem::with_id(app, "open", "打开 Junction", true, None::<&str>)?,
            &items.autostart,
            &MenuItem::with_id(app, "update", "检查新版本…", true, None::<&str>)?,
            &MenuItem::with_id(app, "uninstall", "卸载系统组件…", true, None::<&str>)?,
            &sep()?,
            &MenuItem::with_id(app, "quit", "退出 Junction", true, None::<&str>)?,
        ],
    )?;
    TrayIconBuilder::with_id("main")
        .icon_templated(Image::from_bytes(include_bytes!("../icons/tray.png"))?)
        .tooltip("Junction")
        .menu(&menu)
        .show_menu_on_left_click(true)
        .on_menu_event(|app, e| on_menu(app, e.id().as_ref()))
        .build(app)?;
    Ok(items)
}

/// 启动流程：初始化数据目录 → 确保 helper 是 App 里这一版 → 拉起管理服务 → 打开窗口。
fn start(app: AppHandle, items: Items) {
    let bin_dir = match app.path().resource_dir() {
        Ok(d) => d.join("bin"),
        Err(e) => return fatal(&app, &format!("找不到 App 资源目录：{e}")),
    };
    let server = match Server::prepare(&bin_dir) {
        Ok(s) => Arc::new(s),
        Err(e) => return fatal(&app, &e),
    };
    if !helper::up_to_date(&bin_dir) {
        items.status.set_text("正在安装系统组件…").ok();
        if let Err(e) = helper::install(&bin_dir, &server::data_dir().join("mihomo")) {
            return fatal(
                &app,
                &format!("没有装好系统组件，Junction 无法接管网络：{e}"),
            );
        }
    }
    if let Err(e) = server.spawn() {
        return fatal(&app, &e);
    }
    if !server.wait_ready(Duration::from_secs(30)) {
        server.stop();
        let log = Server::log_path();
        return fatal(&app, &format!("管理服务没有启动，日志见 {}", log.display()));
    }
    app.manage(Shell {
        server: server.clone(),
        bin_dir,
        items,
    });
    if !std::env::args().any(|a| a == "--autostart") {
        open_window(&app);
    }
    let a = app.clone();
    std::thread::spawn(move || loop {
        refresh(&a);
        std::thread::sleep(Duration::from_secs(3));
    });
    let (a, b) = (app.clone(), app.clone());
    server.supervise(
        move || {
            if let Some(w) = a.get_webview_window("main") {
                if let Ok(url) = a.state::<Shell>().server.backend.session_url().parse() {
                    w.navigate(url).ok();
                }
            }
        },
        move || {
            helper::shutdown().ok();
            fatal(
                &b,
                &format!(
                    "管理服务反复退出，已关闭代理。日志见 {}",
                    Server::log_path().display()
                ),
            );
        },
    );
}

fn refresh(app: &AppHandle) {
    let shell = app.state::<Shell>();
    let it = &shell.items;
    let b = &shell.server.backend;
    let st = match b.status() {
        Ok(st) => st,
        Err(e) => {
            it.status.set_text(short(&e)).ok();
            it.tun.set_enabled(false).ok();
            it.proxy.set_enabled(false).ok();
            return;
        }
    };
    let running = b.kernel_running().unwrap_or(false);
    let mut text = String::from(if running {
        "代理运行中"
    } else {
        "内核没有运行"
    });
    if running && st.tun {
        text.push_str(" · TUN");
    }
    if running && st.system_proxy {
        text.push_str(&format!(" · 系统代理 {}", st.system_proxy_port));
    }
    it.status.set_text(text).ok();
    it.tun.set_checked(st.tun).ok();
    it.tun.set_enabled(!st.pending).ok();
    it.tun
        .set_text(if st.pending {
            "TUN 模式（有未应用的修改，先在页面上应用）"
        } else {
            "TUN 模式"
        })
        .ok();
    it.proxy.set_checked(st.system_proxy).ok();
    it.proxy.set_enabled(true).ok();
}

/// 菜单项放不下长报错，截到 40 个字，完整原因点开关时会弹窗显示。
fn short(msg: &str) -> String {
    let mut s: String = msg.chars().take(40).collect();
    if msg.chars().count() > 40 {
        s.push('…');
    }
    s
}

fn on_menu(app: &AppHandle, id: &str) {
    let app = app.clone();
    let id = id.to_string();
    // 菜单回调在主线程，网络请求和阻塞对话框都放到后台线程
    std::thread::spawn(move || match id.as_str() {
        "open" => open_window(&app),
        "tun" | "proxy" => toggle(&app, &id),
        "autostart" => {
            let al = app.autolaunch();
            let on = al.is_enabled().unwrap_or(false);
            if let Err(e) = if on { al.disable() } else { al.enable() } {
                error(&app, &format!("设置登录时自动启动失败：{e}"));
            }
            if let Some(s) = app.try_state::<Shell>() {
                s.items
                    .autostart
                    .set_checked(al.is_enabled().unwrap_or(false))
                    .ok();
            }
        }
        "update" => check_update(&app),
        "uninstall" => uninstall(&app),
        "quit" => quit(&app),
        _ => {}
    });
}

fn toggle(app: &AppHandle, id: &str) {
    let Some(shell) = app.try_state::<Shell>() else {
        return;
    };
    let b = &shell.server.backend;
    let res = b.status().and_then(|st| {
        if id == "tun" {
            b.send(
                "PUT",
                "/api/desktop/tun",
                Some(json!({ "enabled": !st.tun })),
            )
        } else {
            b.send(
                "PUT",
                "/api/desktop/system-proxy",
                Some(json!({ "enabled": !st.system_proxy })),
            )
        }
    });
    if let Err(e) = res {
        error(app, &e);
    }
    refresh(app);
}

fn open_window(app: &AppHandle) {
    if let Some(w) = app.get_webview_window("main") {
        w.show().ok();
        w.set_focus().ok();
        return;
    }
    let Some(shell) = app.try_state::<Shell>() else {
        return;
    };
    let Ok(url) = shell.server.backend.session_url().parse() else {
        return;
    };
    let w = WebviewWindowBuilder::new(app, "main", WebviewUrl::External(url))
        .title("Junction")
        .inner_size(1180.0, 780.0)
        .min_inner_size(380.0, 560.0)
        // Tauri 的文件拖入处理会吞掉网页里的 HTML5 拖放（规则、分组的拖动排序）；页面不需要拖入文件
        .disable_drag_drop_handler()
        .build();
    match w {
        Ok(w) => {
            let hide = w.clone();
            w.on_window_event(move |e| {
                if let WindowEvent::CloseRequested { api, .. } = e {
                    api.prevent_close();
                    hide.hide().ok();
                }
            });
            w.set_focus().ok();
        }
        Err(e) => error(app, &format!("打开窗口失败：{e}")),
    }
}

fn check_update(app: &AppHandle) {
    let current = app.package_info().version.to_string();
    match update::check(&current) {
        Ok(Some(r)) => {
            let go = confirm(
                app,
                &format!("有新版本 {}（当前 {current}）。下载后把新的 Junction 拖进“应用程序”替换即可，配置会保留。", r.tag_name),
                "去下载",
            );
            if go {
                std::process::Command::new("/usr/bin/open")
                    .arg(&r.html_url)
                    .spawn()
                    .ok();
            }
        }
        Ok(None) => info(app, &format!("已经是最新版本（{current}）。")),
        Err(e) => error(app, &e),
    }
}

fn uninstall(app: &AppHandle) {
    let ok = confirm(
        app,
        "卸载系统组件会关闭系统代理、停止代理内核，然后退出 Junction。配置和订阅会保留，下次打开 Junction 时会重新安装。",
        "卸载并退出",
    );
    if !ok {
        return;
    }
    let Some(shell) = app.try_state::<Shell>() else {
        return;
    };
    if let Err(e) = helper::uninstall(&shell.bin_dir) {
        if e != "已取消" {
            error(app, &format!("卸载失败：{e}"));
        }
        return;
    }
    shell.server.stop();
    app.exit(0);
}

/// 退出 App 就关掉代理（方案 A）：系统代理关闭、内核停止，但“开着系统代理”的意愿保留，下次启动时恢复。
fn quit(app: &AppHandle) {
    if let Some(shell) = app.try_state::<Shell>() {
        if let Err(e) = close_proxy(&shell) {
            error(
                app,
                &format!("没能关闭代理：{e}。可以在“系统设置 → 网络”里手动关闭代理。"),
            );
        }
        shell.server.stop();
    }
    app.exit(0);
}

fn close_proxy(shell: &Shell) -> Result<(), String> {
    match shell.server.backend.send("POST", "/api/desktop/quit", None) {
        Ok(_) => Ok(()),
        Err(_) => helper::shutdown(),
    }
}

fn fatal(app: &AppHandle, msg: &str) {
    if let Some(s) = app.try_state::<Shell>() {
        s.server.stop();
    }
    error(app, msg);
    app.exit(1);
}

fn error(app: &AppHandle, msg: &str) {
    app.dialog()
        .message(msg)
        .title("Junction")
        .kind(MessageDialogKind::Error)
        .blocking_show();
}

fn info(app: &AppHandle, msg: &str) {
    app.dialog()
        .message(msg)
        .title("Junction")
        .kind(MessageDialogKind::Info)
        .blocking_show();
}

fn confirm(app: &AppHandle, msg: &str, ok: &str) -> bool {
    app.dialog()
        .message(msg)
        .title("Junction")
        .kind(MessageDialogKind::Warning)
        .buttons(MessageDialogButtons::OkCancelCustom(
            ok.into(),
            "取消".into(),
        ))
        .blocking_show()
}
