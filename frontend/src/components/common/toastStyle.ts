// 轻提示（toast）的**唯一配色与形状**：主题色底 + 白字 + 大圆角。
//
// 全局 `Toast`（视口底部）与设置弹窗内那条（`layout/settings/SettingsToast`）共用
// 这一份：两处以前各写一串 `bg-ink text-canvas` 与 `bg-brand text-white`，同一句
// 「已保存」在对话里和在设置里长得不一样。**改配色只改这里**。
//
// 底色 `bg-brand`（浅色 #0284c7，深色 #38bdf8）+ `text-white` 是按「全站统一用
// 主题色底白字」定的。浅色主色对白字约 4.1:1，比旧陶土色更接近 AA，但深色主题的
// 亮蓝对白字对比不足；`font-medium` 与阴影兜底，且只短暂出现。要改配色请动
// `--c-brand` 本身，不要在这里换回深底浅字（`bg-ink/text-canvas` 在深色下会浮成
// 灰底浅字，几乎看不见）。
//
// 内边距由各宿主自己给（底部那条 py-2、设置页那条 py-1.5，高度差来自行高不同）。
export const TOAST_BOX = "rounded-xl bg-brand font-medium leading-relaxed text-white shadow-xl";
