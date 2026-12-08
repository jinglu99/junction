//! 检查新版本：只提示，不自动下载替换。装的是 rc 版时 rc 和正式版都提示；装的是正式版时只提示正式版。

use std::time::Duration;

use semver::Version;
use serde::Deserialize;

const RELEASES: &str = "https://api.github.com/repos/jinglu99/junction/releases?per_page=30";

#[derive(Deserialize, Clone)]
pub struct Release {
    pub tag_name: String,
    #[serde(default)]
    pub prerelease: bool,
    #[serde(default)]
    pub draft: bool,
    pub html_url: String,
}

fn parse(tag: &str) -> Option<Version> {
    Version::parse(tag.trim_start_matches('v')).ok()
}

/// 比当前版本新、且符合当前通道的最新发布。
pub fn newer(current: &str, releases: &[Release]) -> Option<Release> {
    let cur = parse(current)?;
    let want_pre = !cur.pre.is_empty();
    releases
        .iter()
        .filter(|r| !r.draft && (want_pre || !r.prerelease))
        .filter_map(|r| parse(&r.tag_name).map(|v| (v, r)))
        .filter(|(v, _)| *v > cur && (want_pre || v.pre.is_empty()))
        .max_by(|a, b| a.0.cmp(&b.0))
        .map(|(_, r)| r.clone())
}

pub fn check(current: &str) -> Result<Option<Release>, String> {
    let releases: Vec<Release> = ureq::AgentBuilder::new()
        .timeout(Duration::from_secs(20))
        .build()
        .get(RELEASES)
        .set("User-Agent", "junction-desktop")
        .set("Accept", "application/vnd.github+json")
        .call()
        .map_err(|e| match e {
            ureq::Error::Status(404, _) => {
                "GitHub 上看不到 Junction 的发布（仓库是私有的时匿名检查不了），请到仓库的 Releases 页查看。"
                    .to_string()
            }
            e => format!("读取 GitHub 发布信息失败：{e}"),
        })?
        .into_json()
        .map_err(|e| format!("发布信息无法解析：{e}"))?;
    Ok(newer(current, &releases))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rel(tag: &str, pre: bool) -> Release {
        Release {
            tag_name: tag.into(),
            prerelease: pre,
            draft: false,
            html_url: format!("https://example.com/{tag}"),
        }
    }

    #[test]
    fn stable_only_sees_stable() {
        let rs = [
            rel("v0.2.0", false),
            rel("v0.3.0-rc.1", true),
            rel("v0.2.1", false),
            rel("v0.1.0", false),
        ];
        assert_eq!(newer("0.2.0", &rs).unwrap().tag_name, "v0.2.1");
        assert!(newer("0.2.1", &rs).is_none());
    }

    #[test]
    fn rc_sees_rc_and_stable() {
        let rs = [
            rel("v0.3.0-rc.2", true),
            rel("v0.3.0-rc.1", true),
            rel("v0.2.1", false),
        ];
        assert_eq!(newer("0.3.0-rc.1", &rs).unwrap().tag_name, "v0.3.0-rc.2");
        let with_final = [rel("v0.3.0", false), rel("v0.3.0-rc.2", true)];
        assert_eq!(newer("0.3.0-rc.2", &with_final).unwrap().tag_name, "v0.3.0");
    }

    #[test]
    fn ignores_drafts_and_bad_tags() {
        let mut d = rel("v9.0.0", false);
        d.draft = true;
        assert!(newer("0.1.0", &[d, rel("nightly", false)]).is_none());
        assert!(newer("not-a-version", &[rel("v1.0.0", false)]).is_none());
    }
}
