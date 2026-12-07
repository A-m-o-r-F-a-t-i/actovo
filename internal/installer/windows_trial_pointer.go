package installer

import (
	"fmt"
	"os"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

func writeWindowsActivePointer(installRoot string, active updateengine.ActiveVersion) error {
	store, err := updateengine.NewStore(installRoot)
	if err != nil {
		return err
	}
	return store.WriteActive(active)
}

func commitWindowsActivePointer(installRoot, transactionID string) error {
	store, err := updateengine.NewStore(installRoot)
	if err != nil {
		return err
	}
	active, err := store.ReadActive()
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if active.State == updateengine.StateCommitted {
		return nil
	}
	if active.State != updateengine.StateTrial {
		return fmt.Errorf("active generation state=%s，不能随 install commit 收敛", active.State)
	}
	if strings.TrimSpace(transactionID) != "" && active.TransactionID != transactionID {
		return fmt.Errorf("active generation trial %s 与 install 事务 %s 不一致", active.TransactionID, transactionID)
	}
	// 保留 TransactionID，崩溃后 recover 能认出“本事务已经 committed pointer”，
	// 从而把 trial 事务补写成 committed，而不是按中断安装回滚 generation。
	return store.WriteActive(updateengine.ActiveVersion{
		SchemaVersion:   updateengine.SchemaVersion,
		ActiveVersion:   active.ActiveVersion,
		FallbackVersion: active.FallbackVersion,
		State:           updateengine.StateCommitted,
		TransactionID:   transactionID,
	})
}

func windowsPointerCommittedBy(installRoot, transactionID string) (bool, error) {
	transactionID = strings.TrimSpace(transactionID)
	if transactionID == "" {
		return false, nil
	}
	store, err := updateengine.NewStore(installRoot)
	if err != nil {
		return false, err
	}
	active, err := store.ReadActive()
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return active.State == updateengine.StateCommitted && active.TransactionID == transactionID, nil
}

func releaseWindowsTrialPointer(installRoot, transactionID string) error {
	store, err := updateengine.NewStore(installRoot)
	if err != nil {
		return err
	}
	active, err := store.ReadActive()
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	want := strings.TrimSpace(transactionID)
	if want == "" || active.TransactionID != want {
		return nil
	}
	if active.State != updateengine.StateTrial && active.State != updateengine.StateCommitted {
		return nil
	}
	if fallback := updateengine.NormalizeVersion(active.FallbackVersion); fallback != "" {
		return store.WriteActive(updateengine.ActiveVersion{
			SchemaVersion: updateengine.SchemaVersion,
			ActiveVersion: fallback,
			State:         updateengine.StateCommitted,
		})
	}
	if err := os.Remove(store.ActivePath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
