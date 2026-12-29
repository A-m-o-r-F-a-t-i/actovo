//go:build windows

package main

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func isRunningElevated() bool {
	var sid *windows.SID
	if err := windows.AllocateAndInitializeSid(
		&windows.SECURITY_NT_AUTHORITY,
		2,
		windows.SECURITY_BUILTIN_DOMAIN_RID,
		windows.DOMAIN_ALIAS_RID_ADMINS,
		0, 0, 0, 0, 0, 0,
		&sid,
	); err != nil {
		return false
	}
	defer windows.FreeSid(sid)
	member, err := windows.Token(0).IsMember(sid)
	return err == nil && member
}

func checkElevatedPrivilege(allowElevated bool) error {
	if allowElevated || strings.EqualFold(strings.TrimSpace(os.Getenv("ACTOVO_ALLOW_ELEVATED")), "true") {
		return nil
	}
	if isRunningElevated() {
		return fmt.Errorf("拒绝以管理员权限启动 Actovo Core；请使用普通用户权限运行，或显式传入 --allow-elevated / ACTOVO_ALLOW_ELEVATED=true")
	}
	return nil
}
