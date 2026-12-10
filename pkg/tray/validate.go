package tray

import (
	"errors"
	"fmt"
	"strings"
)

// ValidateMenu 按契约的硬约束检查一棵菜单树，返回第一条问题。
//
// 检查项（都是肉眼看不出来、只有点下去才知道的那种错）：
//   - 非分隔项必须有 Label
//   - 分隔项不得带 Label / ID / Children
//   - ID 非 0，且**整棵树唯一**（0 留给「没选中」，子菜单与父层共享命名空间）
//   - 子菜单层级 ≤ 4（契约建议 ≤ 2 层：Linux DBusMenu 深层嵌套体验差）
//
// 建议在项目自己的守卫测试里跑一次，别等到线上右键才发现点不动。
func ValidateMenu(items []MenuItem) error {
	seen := map[int]string{}
	return validateMenu(items, 0, seen)
}

func validateMenu(items []MenuItem, depth int, seen map[int]string) error {
	if depth > 4 {
		return errors.New("菜单层级超过 4 层（契约建议 ≤ 2 层）")
	}
	for i, it := range items {
		where := fmt.Sprintf("第 %d 层第 %d 项", depth+1, i+1)
		if it.Separator {
			if it.Label != "" || it.ID != 0 || len(it.Children) > 0 {
				return fmt.Errorf("%s：分隔线不得带 Label / ID / Children", where)
			}
			continue
		}
		if it.Label == "" {
			return fmt.Errorf("%s：Label 为空", where)
		}
		if strings.Contains(it.Label, "\t") {
			return fmt.Errorf("%s：Label 里不要拼 \\t，快捷键请用 Accel 字段", where)
		}
		if strings.Contains(it.Accel, "\t") {
			return fmt.Errorf("%s：Accel 里不要拼 \\t", where)
		}
		if it.ID != 0 {
			if prev, ok := seen[it.ID]; ok {
				return fmt.Errorf("%s：ID %d 与%s 重复（整棵树必须唯一）", where, it.ID, prev)
			}
			seen[it.ID] = where
		} else if len(it.Children) == 0 {
			return fmt.Errorf("%s：可点击项缺少 ID（0 留给「没选中」）", where)
		}
		if err := validateMenu(it.Children, depth+1, seen); err != nil {
			return err
		}
	}
	return nil
}
