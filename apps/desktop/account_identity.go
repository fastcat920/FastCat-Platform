package main

import (
	"encoding/base64"
	"errors"
	"fastcat.local/platform/api"
	"io"
	"os"
	"strings"
)

func readLocalPhoto(path string) ([]byte, error) {
	bad := errors.New("image_size")
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 524288 {
		return nil, bad
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, bad
	}
	defer f.Close()
	check, e := f.Stat()
	if e != nil || !os.SameFile(st, check) {
		return nil, bad
	}
	raw, e := io.ReadAll(io.LimitReader(f, 524289))
	if e != nil || len(raw) == 0 || len(raw) > 524288 {
		return nil, bad
	}
	return raw, nil
}
func (a *app) thumbnail() []byte {
	encoded := a.overview.Account.Avatar
	if len(encoded) > 90000 {
		return nil
	}
	b, e := base64.StdEncoding.DecodeString(encoded)
	if e != nil || len(b) > 65536 {
		return nil
	}
	return b
}
func (a *app) identityForm(op string) page {
	a.page = op
	title := map[string]string{"recover": tr("找回密码"), "emailChange": tr("修改邮箱"), "avatar": tr("更换头像"), "closeAccount": tr("注销账户")}
	p := a.frame(title[op])
	switch op {
	case "avatar":
		if photo := a.thumbnail(); len(photo) > 0 {
			p.picture(photo)
			p.button(tr("恢复默认头像"), "remove-avatar")
		}
		p.field(tr("头像图片路径（PNG 或 JPEG，最多 512 KB）"), "file")
		p.primary(tr("保存头像"), "save-avatar")
	case "closeAccount":
		p.label(tr("注销后无法恢复，剩余套餐权益失效。系统将移除邮箱和头像，保留交易、审计及服务记录。"))
		p.add("password", tr("当前密码"), "password", "")
		p.button(tr("确认注销"), "close-account")
	default:
		reset := op == "recover"
		p.field(yn(reset, tr("登录邮箱"), tr("新邮箱")), "email")
		if !reset {
			p.add("password", tr("当前密码"), "password", "")
		}
		p.button(tr("发送验证码"), "send-code")
		p.field(tr("六位验证码"), "code")
		if reset {
			p.add("password", tr("新密码（至少 10 个字符）"), "password", "")
		}
		p.note(tr("更改后将退出所有设备，需要重新登录。"))
		p.primary(yn(reset, tr("重置密码"), tr("确认修改邮箱")), "verify")
	}
	p.groupServiceRows(0)
	p.backTo(yn(op == "recover", "login", "identity"))
	return p
}
func (a *app) identityAction(op string, f map[string]string) (page, error) {
	keep := page{keep: true}
	bad := errors.New("invalid_input")
	password := f["password"]
	switch op {
	case "save-avatar", "remove-avatar":
		if a.page != "avatar" {
			return keep, bad
		}
		data := []byte{}
		if op == "save-avatar" {
			b, e := readLocalPhoto(strings.TrimSpace(f["file"]))
			if e != nil {
				return keep, e
			}
			data = b
		}
		if e := a.call("avatar", api.Avatar{Image: data}, nil); e != nil {
			return keep, e
		}
		return a.open("profile")
	case "close-account":
		if a.page != "closeAccount" || password == "" {
			return keep, bad
		}
		return a.confirmAction(tr("确认永久注销？"), tr("注销后无法恢复，剩余套餐权益失效。系统将移除邮箱和头像，保留交易、审计及服务记录。"), "profile", "closeAccount", api.CloseAccount{Password: password, Confirm: true}), nil
	}
	reset := a.page == "recover"
	email := strings.TrimSpace(f["email"])
	if !reset && a.page != "emailChange" || !strings.Contains(email, "@") || !reset && password == "" {
		return keep, bad
	}
	if op == "send-code" {
		args := api.IdentityRequest{Email: email}
		if !reset {
			args.Password = password
		}
		if e := a.call(yn(reset, "recoverCode", "emailCode"), args, nil); e != nil {
			return keep, e
		}
		keep.notice = yn(reset, tr("若邮箱已注册，请查收验证码，10 分钟内有效。"), tr("请前往新邮箱查看验证码，10 分钟内有效。"))
		return keep, nil
	}
	code := strings.TrimSpace(f["code"])
	if len(code) != 6 || reset && len(password) < 10 {
		return keep, bad
	}
	if e := a.call(a.page, api.IdentityProof{Email: email, Password: password, Code: code}, nil); e != nil {
		return keep, e
	}
	a.reset()
	p := a.login(false)
	p.notice = yn(reset, tr("密码已更新，请重新登录。"), tr("邮箱已修改，请重新登录。"))
	return p, nil
}
