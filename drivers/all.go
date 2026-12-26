// Package drivers 通过空导入聚合所有驱动，触发各驱动的 init() 注册。
package drivers

import (
	// drivers/115 被 .gitignore 排除、不入库，空导入会让 clone 后编译失败。
	_ "litepan/drivers/115_Open"
	_ "litepan/drivers/123_Open"
	_ "litepan/drivers/139Cloud"
	_ "litepan/drivers/189Cloud"
	_ "litepan/drivers/Baidu_Open"
	_ "litepan/drivers/Guangya"
	_ "litepan/drivers/LocalFs"
	_ "litepan/drivers/OneDrive"
	_ "litepan/drivers/OpenList"
	_ "litepan/drivers/Quark"
	_ "litepan/drivers/VirtualMedia"
	_ "litepan/drivers/WebDAV"
)
