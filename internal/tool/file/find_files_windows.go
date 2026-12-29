//go:build windows

package file

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

func searchWindowsFilenameIndex(ctx context.Context, directory, query string, limit int, accept func(string) bool) bool {
	if ctx.Err() != nil {
		return false
	}
	// COM 对象和初始化状态绑定同一 Windows 线程，直接查询索引无需启动 Shell。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		var status *ole.OleError
		if !errors.As(err, &status) || status.Code() != 1 {
			return false
		}
	}
	defer ole.CoUninitialize()
	object, err := oleutil.CreateObject("ADODB.Connection")
	if err != nil {
		return false
	}
	defer object.Release()
	connection, err := object.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return false
	}
	defer connection.Release()
	if !discardCOMValue(oleutil.PutProperty(connection, "ConnectionTimeout", 1)) ||
		!discardCOMValue(oleutil.PutProperty(connection, "CommandTimeout", 1)) ||
		!discardCOMValue(oleutil.CallMethod(connection, "Open", `Provider=Search.CollatorDSO;Extended Properties="Application=Windows";`)) {
		return false
	}
	defer func() { discardCOMValue(oleutil.CallMethod(connection, "Close")) }()
	scope := strings.ReplaceAll("file:"+filepath.ToSlash(directory), "'", "''")
	needle := strings.NewReplacer("'", "''", "[", "[[]", "%", "[%]", "_", "[_]").Replace(query)
	statement := fmt.Sprintf("SELECT TOP %d System.ItemPathDisplay FROM SYSTEMINDEX WHERE SCOPE='%s' AND System.FileName LIKE '%%%s%%'", limit+1, scope, needle)
	result, err := oleutil.CallMethod(connection, "Execute", statement)
	if err != nil || result == nil {
		return false
	}
	defer result.Clear()
	rows := result.ToIDispatch()
	if rows == nil {
		return false
	}
	defer func() { discardCOMValue(oleutil.CallMethod(rows, "Close")) }()
	fields, err := oleutil.GetProperty(rows, "Fields")
	if err != nil || fields == nil {
		return false
	}
	defer fields.Clear()
	if fields.ToIDispatch() == nil {
		return false
	}
	field, err := oleutil.GetProperty(fields.ToIDispatch(), "Item", 0)
	if err != nil || field == nil {
		return false
	}
	defer field.Clear()
	if field.ToIDispatch() == nil {
		return false
	}
	for ctx.Err() == nil {
		eof, err := oleutil.GetProperty(rows, "EOF")
		if err != nil || eof == nil {
			return false
		}
		done := eof.Value() == true
		_ = eof.Clear()
		if done {
			return true
		}
		entry, err := oleutil.GetProperty(field.ToIDispatch(), "Value")
		if err != nil || entry == nil {
			return false
		}
		path := entry.ToString()
		_ = entry.Clear()
		if path != "" && !accept(path) {
			return true
		}
		if !discardCOMValue(oleutil.CallMethod(rows, "MoveNext")) {
			return false
		}
	}
	return false
}

func discardCOMValue(value *ole.VARIANT, err error) bool {
	if value != nil {
		_ = value.Clear()
	}
	return err == nil
}
