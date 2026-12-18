#![cfg_attr(all(windows, not(test)), windows_subsystem = "windows")]

use base64::{engine::general_purpose::STANDARD, Engine as _};
use screenshots::Screen;
use serde::{Deserialize, Serialize};
use std::io::{Cursor, Write};
use std::path::Path;
use std::sync::atomic::{AtomicBool, Ordering};
use tauri::{
    menu::{Menu, MenuItem},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Manager, WindowEvent,
};
#[cfg(windows)]
use tauri::Emitter;

const SERVICE: &str = "com.flowdev.desktop";
const ACCOUNT: &str = "remembered-session";

#[derive(Default)]
struct ExitRequested(AtomicBool);

#[derive(Default)]
struct MessageAttention(std::sync::Arc<std::sync::Mutex<MessageAttentionState>>);

#[derive(Default)]
struct MessageAttentionState {
    active: bool,
    running: bool,
}

#[cfg(windows)]
fn message_window_is_foreground(window: &tauri::WebviewWindow) -> bool {
    window.is_visible().unwrap_or(false)
        && !window.is_minimized().unwrap_or(true)
        && window.is_focused().unwrap_or(false)
}

// An entirely transparent tray image can be rendered as a black rectangle by
// Windows. Alternate the normal icon with a visible notification badge instead.
#[cfg(windows)]
fn attention_icon(icon: &tauri::image::Image<'_>) -> tauri::image::Image<'static> {
    let (width, height) = (icon.width(), icon.height());
    let mut rgba = icon.rgba().to_vec();
    let radius = (width.min(height) / 5).max(1) as i64;
    let center_x = width as i64 - radius - 1;
    let center_y = radius;
    for y in 0..height {
        for x in 0..width {
            let dx = x as i64 - center_x;
            let dy = y as i64 - center_y;
            let distance = dx * dx + dy * dy;
            if distance <= radius * radius {
                let color = if distance >= (radius - 1) * (radius - 1) {
                    [255, 255, 255, 255]
                } else {
                    [255, 69, 58, 255]
                };
                let offset = ((y * width + x) * 4) as usize;
                rgba[offset..offset + 4].copy_from_slice(&color);
            }
        }
    }
    tauri::image::Image::new_owned(rgba, width, height)
}

/// Keep the tray icon present while alternating its image, including when the window is hidden.
#[tauri::command]
fn request_message_attention(app: AppHandle) -> Result<(), String> {
    #[cfg(windows)]
    {
        let window = app.get_webview_window("main").ok_or("主窗口不可用")?;
        if message_window_is_foreground(&window) { return Ok(()); }
        let _ = window.request_user_attention(Some(tauri::UserAttentionType::Critical));
        let shared = app.state::<MessageAttention>().0.clone();
        let mut state = shared.lock().map_err(|_| "无法启动消息提醒")?;
        state.active = true;
        if state.running { return Ok(()); }
        state.running = true;
        drop(state);
        std::thread::spawn(move || {
            let Some(tray) = app.tray_by_id("main-tray") else {
                if let Ok(mut state) = shared.lock() { state.active = false; state.running = false; }
                return;
            };
            let Some(icon) = app.default_window_icon().cloned() else {
                if let Ok(mut state) = shared.lock() { state.active = false; state.running = false; }
                return;
            };
            let highlighted = attention_icon(&icon);
            let mut show_icon = false;
            loop {
                let focused = app.get_webview_window("main").map(|window| message_window_is_foreground(&window)).unwrap_or(true);
                let Ok(mut state) = shared.lock() else { break };
                if focused { state.active = false; }
                if !state.active {
                    drop(state);
                    let _ = tray.set_icon(Some(icon.clone()));
                    let Ok(mut state) = shared.lock() else { break };
                    if !state.active { state.running = false; break; }
                    continue;
                }
                drop(state);
                let _ = tray.set_icon(Some(if show_icon { icon.clone() } else { highlighted.clone() }));
                show_icon = !show_icon;
                std::thread::sleep(std::time::Duration::from_millis(600));
            }
        });
    }
    #[cfg(not(windows))]
    let _ = app;
    Ok(())
}

#[tauri::command]
fn clear_message_attention(app: AppHandle) {
    #[cfg(windows)]
    {
        if let Ok(mut state) = app.state::<MessageAttention>().0.lock() { state.active = false; }
        if let Some(window) = app.get_webview_window("main") { let _ = window.request_user_attention(None); }
    }
    #[cfg(not(windows))]
    let _ = app;
}

#[derive(Serialize, Deserialize)]
struct SavedSession {
    server: String,
    token: String,
}

fn entry() -> Result<keyring::Entry, String> {
    keyring::Entry::new(SERVICE, ACCOUNT).map_err(|_| "无法访问系统凭据存储".into())
}

#[tauri::command]
fn save_session(session: SavedSession) -> Result<(), String> {
    if session.server.len() > 2048 || session.token.is_empty() || session.token.len() > 256 {
        return Err("会话信息无效".into());
    }
    let value = serde_json::to_string(&session).map_err(|_| "无法保存会话")?;
    entry()?.set_password(&value).map_err(|_| "无法写入系统凭据存储".into())
}

#[tauri::command]
fn load_session() -> Result<Option<SavedSession>, String> {
    match entry()?.get_password() {
        Ok(value) => serde_json::from_str(&value).map(Some).map_err(|_| "保存的会话无法读取".into()),
        Err(keyring::Error::NoEntry) => Ok(None),
        Err(_) => Err("无法读取系统凭据存储".into()),
    }
}

#[tauri::command]
fn delete_session() -> Result<(), String> {
    match entry()?.delete_credential() {
        Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
        Err(_) => Err("无法删除系统凭据，请重试退出".into()),
    }
}

#[tauri::command]
fn capture_primary_screen() -> Result<String, String> {
    let screens = Screen::all().map_err(|error| format!("无法获取屏幕信息：{error}"))?;
    let screen = screens
        .iter()
        .find(|screen| screen.display_info.is_primary)
        .or_else(|| screens.first())
        .ok_or_else(|| "未检测到可截图的屏幕".to_string())?;
    let image = screen.capture().map_err(|error| format!("无法截取屏幕：{error}"))?;
    let mut bytes = Cursor::new(Vec::new());
    screenshots::image::DynamicImage::ImageRgba8(image)
        .write_to(&mut bytes, screenshots::image::ImageOutputFormat::Png)
        .map_err(|error| format!("无法编码截图：{error}"))?;
    Ok(STANDARD.encode(bytes.into_inner()))
}

fn safe_download_name(value: &str) -> String {
    let candidate = Path::new(value).file_name().and_then(|name| name.to_str()).unwrap_or("image");
    let cleaned: String = candidate.chars().map(|ch| if ch.is_control() || "<>:\"/\\|?*".contains(ch) { '_' } else { ch }).collect();
    let trimmed = cleaned.trim_matches([' ', '.']);
    let path = Path::new(trimmed);
    let stem = path.file_stem().and_then(|s| s.to_str()).unwrap_or("image");
    let extension = path.extension().and_then(|s| s.to_str()).filter(|s| s.len() <= 16).map(|s| format!(".{s}")).unwrap_or_default();
    let reserved = stem.to_ascii_uppercase();
    let prefix = if matches!(reserved.as_str(), "CON" | "PRN" | "AUX" | "NUL" | "COM1" | "COM2" | "COM3" | "COM4" | "COM5" | "COM6" | "COM7" | "COM8" | "COM9" | "LPT1" | "LPT2" | "LPT3" | "LPT4" | "LPT5" | "LPT6" | "LPT7" | "LPT8" | "LPT9") { "_" } else { "" };
    let mut units = 0;
    let base: String = stem.chars().take_while(|ch| { units += ch.len_utf16(); units <= 180 }).collect();
    format!("{prefix}{}{extension}", if base.is_empty() { "image" } else { &base })
}

#[tauri::command]
fn save_image_download(app: tauri::AppHandle, filename: String, data: String) -> Result<String, String> {
    if data.len() > 70 * 1024 * 1024 { return Err("图片下载内容过大".into()); }
    let bytes = STANDARD.decode(data).map_err(|_| "图片下载内容无效".to_string())?;
    let directory = app.path().download_dir().map_err(|_| "无法定位下载目录".to_string())?;
    std::fs::create_dir_all(&directory).map_err(|_| "无法创建 Downloads 目录".to_string())?;
    let name = safe_download_name(&filename);
    let name_path = Path::new(&name);
    let stem = name_path.file_stem().and_then(|s| s.to_str()).unwrap_or("image");
    let extension = name_path.extension().and_then(|s| s.to_str()).map(|s| format!(".{s}")).unwrap_or_default();
    for index in 0..10000 {
        let candidate = if index == 0 { name.clone() } else { format!("{stem} ({index}){extension}") };
        let path = directory.join(candidate);
        match std::fs::OpenOptions::new().write(true).create_new(true).open(&path) {
            Ok(mut file) => {
                if file.write_all(&bytes).is_err() { drop(file); let _ = std::fs::remove_file(&path); return Err("无法保存图片到下载目录".into()); }
                return path.to_str().map(str::to_string).ok_or_else(|| "图片保存路径无效".to_string());
            }
            Err(error) if error.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(_) => return Err("无法保存图片到下载目录".into()),
        }
    }
    Err("下载目录中同名文件过多".into())
}

#[tauri::command]
fn save_account_credentials(app: tauri::AppHandle, content: String) -> Result<String, String> {
    if content.len() > 4 * 1024 * 1024 { return Err("凭据文件过大".into()); }
    let directory = app.path().download_dir().map_err(|_| "无法定位下载目录".to_string())?;
    save_credentials_in(&directory, &content)
}

fn save_credentials_in(directory: &Path, content: &str) -> Result<String, String> {
    std::fs::create_dir_all(&directory).map_err(|_| "无法创建下载目录".to_string())?;
    for index in 0..10000 {
        let name = if index == 0 { "flowdev-credentials.csv".to_string() } else { format!("flowdev-credentials ({index}).csv") };
        let path = directory.join(name);
        let mut options = std::fs::OpenOptions::new();
        options.write(true).create_new(true);
        #[cfg(unix)]
        { use std::os::unix::fs::OpenOptionsExt; options.mode(0o600); }
        match options.open(&path) {
            Ok(mut file) => {
                if file.write_all(content.as_bytes()).is_err() { drop(file); let _ = std::fs::remove_file(&path); return Err("无法保存凭据文件".into()); }
                return path.to_str().map(str::to_string).ok_or_else(|| "保存路径无效".into());
            }
            Err(error) if error.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(_) => return Err("无法保存凭据文件".into()),
        }
    }
    Err("下载目录中同名文件过多".into())
}

fn show_main_window(app: &AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.show();
        let _ = window.unminimize();
        let _ = window.set_focus();
    }
}

const WINDOWS_NOTIFICATION_ID: &str = "com.flowdev.desktop";
const WINDOWS_NOTIFICATION_EVENT: &str = "flowdev-notification-activated";

fn desktop_notification_payload(
    id: String,
    title: String,
    body: String,
) -> Result<(String, String, String), String> {
    let id = id.trim();
    if id.is_empty() || id.chars().count() > 256 || id.chars().any(char::is_control) {
        return Err("通知标识无效".into());
    }
    let clean = |value: &str, limit: usize| -> String {
        value
            .trim()
            .chars()
            .filter(|character| *character != '\0')
            .take(limit)
            .collect()
    };
    let title = clean(&title, 120);
    if title.is_empty() {
        return Err("通知标题不能为空".into());
    }
    Ok((id.to_string(), title, clean(&body, 500)))
}

#[cfg(windows)]
fn windows_notification_app_id() -> &'static str {
    let executable_dir = std::env::current_exe().ok()
        .and_then(|path| path.parent().and_then(|dir| dir.canonicalize().ok()));
    let installed = [windows_registry::CURRENT_USER, windows_registry::LOCAL_MACHINE]
        .iter()
        .filter_map(|root| root.open(r"Software\Microsoft\Windows\CurrentVersion\Uninstall\FlowDev").ok())
        .filter_map(|key| key.get_string("InstallLocation").ok())
        .filter_map(|location| std::path::Path::new(location.trim().trim_matches('"')).canonicalize().ok())
        .any(|location| executable_dir.as_ref() == Some(&location));
    if installed { WINDOWS_NOTIFICATION_ID } else { tauri_winrt_notification::Toast::POWERSHELL_APP_ID }
}

#[cfg(windows)]
fn show_windows_toast(
    app_id: &str,
    notification_id: &str,
    title: &str,
    body: &str,
    on_activated: impl Fn(String) + Send + 'static,
) -> Result<(), String> {
    use tauri_winrt_notification::{Sound, Toast};
    let activated_id = notification_id.to_string();
    Toast::new(app_id)
        .title(title)
        .text1(body)
        .sound(Some(Sound::Default))
        .on_activated(move |_| {
            on_activated(activated_id.clone());
            Ok(())
        })
        .show()
        .map_err(|error| error.to_string())
}

/// Send a Windows toast directly so WinRT errors reach the UI instead of being
/// discarded by the notification plugin's background task.
#[tauri::command]
fn send_windows_notification(
    app: AppHandle,
    id: String,
    title: String,
    body: String,
) -> Result<(), String> {
    let (id, title, body) = desktop_notification_payload(id, title, body)?;

    #[cfg(windows)]
    {
        // The installer registers FlowDev's shortcut. Standalone builds need an already
        // registered identity or Windows may silently discard the toast.
        let handle = app.clone();
        return show_windows_toast(
            windows_notification_app_id(),
            &id,
            &title,
            &body,
            move |notification_id| {
                let _ = handle.emit(WINDOWS_NOTIFICATION_EVENT, notification_id);
            },
        )
        .map_err(|error| format!("发送 Windows 通知失败：{error}"));
    }

    #[cfg(not(windows))]
    {
        let _ = (app, id, title, body);
        Err("此通知接口仅支持 Windows".into())
    }
}

#[tauri::command]
fn send_macos_notification(
    app: AppHandle,
    id: i32,
    title: String,
    body: String,
) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    {
        let (_, title, body) = desktop_notification_payload(id.to_string(), title, body)?;
        let _ = app;
        let mut notification = notify_rust::Notification::new();
        notification
            .summary(&title)
            .body(&body)
            .sound_name("Ping")
            .id(id.to_string());
        return notification.show().map(|_| ()).map_err(|error| error.to_string());
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = (app, id, title, body);
        Err("此通知接口仅支持 macOS".into())
    }
}

#[tauri::command]
async fn macos_notification_permission(request: bool) -> Result<String, String> {
    #[cfg(target_os = "macos")]
    {
        use mac_usernotifications::AuthorizationStatus;

        if request {
            if notify_rust::request_auth()
                .await
                .map_err(|error| format!("无法请求 macOS 通知权限：{error}"))?
            {
                return Ok("granted".into());
            }
        }
        let settings = notify_rust::get_notification_settings()
            .await
            .map_err(|error| format!("无法读取 macOS 通知权限：{error}"))?;
        return Ok(match settings.authorization_status {
            AuthorizationStatus::Authorized | AuthorizationStatus::Provisional => "granted",
            AuthorizationStatus::NotDetermined => "prompt",
            AuthorizationStatus::Denied => "denied",
            AuthorizationStatus::Ephemeral | AuthorizationStatus::Unknown => "unavailable",
        }.into());
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = request;
        Err("此接口仅支持 macOS".into())
    }
}

#[tauri::command]
fn exit_app(app: AppHandle, exit: tauri::State<'_, ExitRequested>) -> Result<(), String> {
    exit.0.store(true, Ordering::SeqCst);
    app.exit(0);
    Ok(())
}

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| show_main_window(app)))
        .plugin(tauri_plugin_deep_link::init())
        .manage(ExitRequested::default())
        .manage(MessageAttention::default())
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_global_shortcut::Builder::new().build())
        .setup(|app| {
            #[cfg(target_os = "macos")]
            notify_rust::set_application("com.flowdev.desktop")?;
            let open_item = MenuItem::with_id(app, "open", "打开 FlowDev", true, None::<&str>)?;
            let quit_item = MenuItem::with_id(app, "quit", "退出 FlowDev", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&open_item, &quit_item])?;
            let mut tray = TrayIconBuilder::with_id("main-tray")
                .tooltip("FlowDev")
                .menu(&menu)
                .show_menu_on_left_click(false)
                .on_menu_event(|app, event| match event.id().as_ref() {
                    "open" => show_main_window(app),
                    "quit" => {
                        app.state::<ExitRequested>().0.store(true, Ordering::SeqCst);
                        app.exit(0);
                    }
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if let TrayIconEvent::Click { button: MouseButton::Left, button_state: MouseButtonState::Up, .. } = event {
                        show_main_window(tray.app_handle());
                    }
                });
            if let Some(icon) = app.default_window_icon() {
                tray = tray.icon(icon.clone());
            }
            tray.build(app)?;
            Ok(())
        })
        .on_window_event(|window, event| {
            if window.label() == "main" {
                if let WindowEvent::CloseRequested { api, .. } = event {
                    if !window.app_handle().state::<ExitRequested>().0.load(Ordering::SeqCst) {
                        api.prevent_close();
                        let _ = window.hide();
                    }
                }
            }
        })
        .invoke_handler(tauri::generate_handler![save_session, load_session, delete_session, capture_primary_screen, save_image_download, save_account_credentials, exit_app, send_windows_notification, send_macos_notification, macos_notification_permission, request_message_attention, clear_message_attention])
        .run(tauri::generate_context!())
        .expect("failed to start FlowDev");
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(windows)]
    #[test]
    fn attention_icon_adds_badge_without_erasing_original() {
        let original = tauri::image::Image::new_owned(vec![42; 32 * 32 * 4], 32, 32);
        let highlighted = attention_icon(&original);
        assert_eq!(&highlighted.rgba()[..4], &[42; 4]);
        let center = ((6 * 32 + 25) * 4) as usize;
        assert_eq!(&highlighted.rgba()[center..center + 4], &[255, 69, 58, 255]);
        assert_eq!(original.rgba(), &[42; 32 * 32 * 4]);
    }

    #[test]
    fn desktop_notification_payload_preserves_unicode_and_bounds_content() {
        let (id, title, body) = desktop_notification_payload(
            " flowdev-desktop-test ".into(),
            " FlowDev 测试通知 ".into(),
            "这是一条测试消息".into(),
        ).unwrap();
        assert_eq!(id, "flowdev-desktop-test");
        assert_eq!(title, "FlowDev 测试通知");
        assert_eq!(body, "这是一条测试消息");

        let long_title = "通知".repeat(80);
        let long_body = "消息".repeat(300);
        let (_, title, body) = desktop_notification_payload("1".into(), long_title, long_body).unwrap();
        assert_eq!(title.chars().count(), 120);
        assert_eq!(body.chars().count(), 500);
    }

    #[test]
    fn desktop_notification_payload_rejects_empty_or_invalid_fields() {
        assert!(desktop_notification_payload("1".into(), "   ".into(), "消息".into()).is_err());
        assert!(desktop_notification_payload("".into(), "标题".into(), "消息".into()).is_err());
        assert!(desktop_notification_payload("1\n2".into(), "标题".into(), "消息".into()).is_err());
    }

    #[test]
    fn saved_session_contains_no_password() {
        let value = serde_json::to_string(&SavedSession { server: "https://example.com".into(), token: "test-token".into() }).unwrap();
        assert_eq!(value, r#"{"server":"https://example.com","token":"test-token"}"#);
        let decoded: SavedSession = serde_json::from_str(&value).unwrap();
        assert_eq!(decoded.token, "test-token");
    }

    #[test]
    fn credential_download_preserves_content_and_existing_files() {
        let nonce = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap().as_nanos();
        let directory = std::env::temp_dir().join(format!("flowdev-credentials-test-{}-{nonce}", std::process::id()));
        std::fs::create_dir(&directory).unwrap();
        let first = save_credentials_in(&directory, "first").unwrap();
        let second = save_credentials_in(&directory, "second").unwrap();
        assert_ne!(first, second);
        assert_eq!(std::fs::read_to_string(first).unwrap(), "first");
        assert_eq!(std::fs::read_to_string(second).unwrap(), "second");
        std::fs::remove_dir_all(directory).unwrap();
    }

    #[test]
    fn system_credential_store_round_trip() {
        if std::env::var_os("FLOWDEV_TEST_KEYRING").is_none() { return; }
        let account = format!("integration-test-{}-{}", std::process::id(),
            std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap().as_nanos());
        let item = keyring::Entry::new(SERVICE, &account).unwrap();
        item.set_password("temporary-test-token").unwrap();
        assert_eq!(item.get_password().unwrap(), "temporary-test-token");
        item.delete_credential().unwrap();
        assert!(matches!(item.get_password(), Err(keyring::Error::NoEntry)));
    }

}
