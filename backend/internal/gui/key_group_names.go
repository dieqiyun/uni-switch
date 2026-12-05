package gui

import (
	"fmt"
	"sync"

	"github.com/dieqiyun/uni-switch/backend/internal/provider"
	"github.com/dieqiyun/uni-switch/backend/internal/settings"
)

func init() {
	system := sync.OnceValue(systemLang)
	provider.DefaultKeyGroupName = func(n int) string {
		label := "Group %d"
		switch trayLang(settings.Shared().Lang, system) {
		case "zh":
			label = "分组 %d"
		case "zh-TW":
			label = "分組 %d"
		case "ja":
			label = "グループ %d"
		case "de":
			label = "Gruppe %d"
		}
		return fmt.Sprintf(label, n)
	}
}
