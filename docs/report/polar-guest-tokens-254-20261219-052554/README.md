# 中间 run（非最终）

- `polar-guest-tokens-254-20261219-051809`：7f60b792 首次 live 运行，287 PASS / 2 FAIL（guest 密码会话 POST token 被 manager middleware 403）；据此定位 middleware 修复 4596e07c。
- `polar-guest-tokens-254-20261219-052554`：4596e07c live 运行，290 PASS / 0 FAIL；随后 c4080431 对齐字面子集并收窄 middleware。
- 最终版本与证据见 `docs/report/polar-guest-tokens-254-20261219-053622/`。
