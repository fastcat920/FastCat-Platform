//go:build fcplab

// This file only participates in disposable private integration builds.
// The directory is on tmpfs and is destroyed after the two launches.
package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type labVault string

func (v labVault) Load() (secrets, error) {
	var s secrets
	b, e := os.ReadFile(string(v))
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return s, e
	}
	e = json.Unmarshal(b, &s)
	return s, e
}
func (v labVault) Save(s secrets) error { b, _ := json.Marshal(s); return atomicFile(string(v), b) }

var fixture struct{ mode, digest, email, secret, photo string }

const testPhoto = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func prepareLab(a *app) error {
	root := os.Getenv("FCP_NATIVE_FIXTURE")
	if root == "" {
		return errors.New("missing lab root")
	}
	var e error
	a.settings, e = os.ReadFile(filepath.Join(root, "client.json"))
	if e != nil {
		return e
	}
	a.lab = true
	a.dir = filepath.Join(root, "test-profile")
	a.vault = labVault(filepath.Join(a.dir, "lab-only.json"))
	fixture.mode = os.Getenv("FCP_EXERCISE")
	if fixture.mode == "upgrade" {
		if a.receipt != nil {
			if os.Getenv("FCP_LAB_ROLLBACK") == "1" {
				if !a.receipt.Rollback && a.target.Build == 2 {
					return errors.New("simulated early failure")
				}
				if a.receipt.Rollback && a.target.Build == 1 {
					fixture.mode = "upgraded"
					return nil
				}
			}
			if a.receipt.Rollback || a.target.Build != 2 {
				return errors.New("failed upgrade")
			}
			fixture.mode = "upgraded"
		}
		return nil
	}
	fixture.email = nonce() + "@example.invalid"
	fixture.secret = nonce()
	if fixture.mode == "fresh" {
		fixture.photo = filepath.Join(root, "sample.png")
		sample, e := base64.StdEncoding.DecodeString(testPhoto)
		if e != nil {
			return e
		}
		if e = os.WriteFile(fixture.photo, sample, 0600); e != nil {
			return e
		}
	}
	return nil
}
func labDrive(w *window) error {
	if fixture.mode == "upgrade" || fixture.mode == "upgraded" {
		return driveUpdate(w)
	}
	if fixture.mode == "" {
		return nil
	}
	fresh := fixture.mode == "fresh"
	if !fresh && fixture.mode != "resume" {
		return errors.New("invalid exercise")
	}
	type click struct {
		page, button, required string
		values                 map[string]string
	}
	delay := " ms"
	if os.Getenv("FCP_EXPECTED_CONFIG") == "candidate" {
		delay = "⚡"
	}
	steps := []click{}
	if fresh {
		steps = append(steps, click{"login", "register", "登录快猫", nil}, click{"register", "signup", "创建账户", map[string]string{"agree": "yes", "email": fixture.email, "password": fixture.secret}},
			click{"home", "profile", "尚未开通套餐", nil}, click{"profile", "identity", "我的服务", nil}, click{"identity", "avatar", "更换头像", nil}, click{"avatar", "save-avatar", "保存头像", map[string]string{"file": fixture.photo}}, click{"profile", "store", "我的服务", nil}, click{"store", "purchase:pair", "立即购买", nil}, click{"checkout", "checkout", "¥19.00", nil}, click{"orders", "receipt:", "待支付", nil}, click{"receipt", "receiptPay", "模拟支付", nil}, click{"receipt", "home", "已完成", nil}, click{"home", "support", "在线客服", nil},
			click{"support", "send", "发送", map[string]string{"text": "FastCat desk exercise"}}, click{"support", "home", "FastCat desk exercise", nil})
	}
	steps = append(steps, click{"home", "inbox", "消息中心", nil})
	if os.Getenv("FCP_TEST_ANNOUNCEMENTS") == "1" {
		steps = append(steps, click{"inbox", "noticeMessages", "全部", nil}, click{"inbox", "noticeAnnouncements", "公告", nil}, click{"noticeAnnouncements", "noticeArticle:lab-news", yn(fresh, "● 测试公告", "测试公告"), nil}, click{"noticeArticle", "noticeAnnouncements", "FastCat announcement preview", nil}, click{"noticeAnnouncements", "inbox", "测试公告", nil})
	}
	steps = append(steps, click{"inbox", "profile", "公告", nil},
		click{"profile", "content", "文档", nil}, click{"content", "profile", "使用文档", nil},
		click{"profile", "traffic", "流量明细", nil}, click{"traffic", "profile", "流量明细", nil},
		click{"profile", "version", "当前版本", nil}, click{"profile", "profile", "检查更新", nil},
		click{"profile", "tools", "工具设置", nil}, click{"profile", "noticeSettings", "通知偏好", nil},
		click{"noticeSettings", "noticeMessageSound", "消息提示音", nil}, click{"noticeSettings", "noticeMessageSound", "消息提示音", nil},
		click{"noticeSettings", "noticeQuiet", "免打扰", nil}, click{"noticeQuiet", "noticeSave", "开始时间", map[string]string{"start": "22:00", "end": "08:00"}}, click{"noticeSettings", "tools", "22:00", nil}, click{"profile", "profile", "工具设置", nil}, click{"profile", "devices", "设备管理", nil}, click{"devices", "profile", "当前设备", nil}, click{"profile", "orders", "订单记录", nil}, click{"orders", "profile", "已完成", nil}, click{"profile", "home", "", nil},
		click{"home", "lines", "节点选择", nil}, click{"lines", "latency", delay, nil}, click{"lines", "latency:one", delay, nil},
		click{"lines", "home", delay, nil}, click{"home", "connect", "未连接", nil}, click{"home", "routing-mode:global", "智能分流", nil}, click{"home", "routing-mode:rule", "全局代理", nil}, click{"home", "disconnect", "127.0.0.1:", nil}, click{"home", "profile", "未连接", nil}, click{"profile", "tools", "工具设置", nil},
		click{"profile", "tool:about", "关于", nil}, click{"profile", "check", "当前版本", nil}, click{"profile", "", "已是最新版本", nil})
	if w.step >= len(steps) {
		return errors.New("unexpected end")
	}
	step := steps[w.step]
	if w.current.err {
		return fmt.Errorf("step %d failed in %s: %s", w.step, w.current.section, w.current.notice)
	}
	if time.Since(w.since) > 8*time.Second {
		return fmt.Errorf("step %d timed out in %s", w.step, w.current.section)
	}
	if w.current.section != step.page || w.current.measuring || time.Since(w.since) < 400*time.Millisecond {
		return nil
	}
	// These are detail pages in the main window on both desktop platforms.
	parent := map[string]string{
		"inbox": "home", "lines": "home", "support": "home", "checkout": "store",
		"identity": "profile", "avatar": "identity", "content": "profile",
		"traffic": "profile", "devices": "profile", "orders": "profile",
	}[step.page]
	if parent != "" && (len(w.current.tabs) == 0 || w.current.shortcut.id != parent || w.current.shortcut.badged()) {
		return fmt.Errorf("missing detail navigation in %s", step.page)
	}
	text := w.current.title + " " + w.current.notice + " " + w.current.shortcut.text + " " + w.current.support.text
	for _, option := range w.current.more {
		text += " " + option.title
	}
	act := step.button
	for _, r := range w.current.rows {
		text += " " + r.text
		if r.menuRow && r.toggle == nil {
			text += " " + r.value
		}
		if strings.HasPrefix(r.id, "choose:") {
			text += " " + r.detail
		}
		if act == "latency:one" && r.hasDelay() && strings.HasPrefix(r.id, "choose:") {
			act = "latency:" + r.id
		}
		if step.button == "receipt:" && strings.HasPrefix(r.id, "receipt:") {
			act = r.id
		}
	}
	if step.page == "profile" && step.button == "devices" {
		found := false
		for _, r := range w.current.rows {
			if r.kind == "image" && len(r.image) > 0 {
				found = true
			}
		}
		if !found {
			return errors.New("profile picture missing")
		}
	}
	if step.page == "noticeAnnouncements" && !fresh && strings.Contains(text, "● 测试公告") {
		return errors.New("read announcement was restored as unread")
	}
	if !strings.Contains(text, step.required) {
		return fmt.Errorf("missing control in %s at %d", step.page, w.step)
	}
	if act == "" {
		fmt.Printf("PASS native %s controls=%d purchase=ok quic=ok proxy=ok upgrade=ok\n", fixture.mode, w.step)
		w.ui.quit()
		return nil
	}
	if !w.ui.activate(act, step.values) {
		return fmt.Errorf("cannot activate step %d in %s", w.step, step.page)
	}
	w.step++
	w.since = time.Now()
	return nil
}
