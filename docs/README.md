> 本文档仅有简体中文版本（中文文档索引）。

# LightStar 文档索引

本页汇总仓库中由项目维护的文档，并列出各文档的简体中文版与英文版。除根目录 README
（由本索引导航）外，提供中英文对照的文档会在顶部显示 English 与简体中文之间的
语言切换链接；CLI 指南、产品路线图、架构说明、多节点管理设计和本索引本身仅有
简体中文版本。

<!-- TOC -->
## 目录

- [文档目录结构](#文档目录结构)
- [项目文档](#项目文档)
- [未翻译的第三方上游文档](#未翻译的第三方上游文档)
- [翻译约定](#翻译约定)
<!-- /TOC -->

## 文档目录结构

```text
lightstar/
├── README.md / README.en.md           # 项目总览（中文默认）与英文版本
├── docs/
│   ├── README.md                      # 文档索引（本页）
│   ├── architecture.md                # 当前实现的架构、模块与关键流程
│   ├── images/architecture.svg        # 总体架构图（SVG 源文件）
│   ├── images/ai-test-delivery-architecture.svg  # AI 测试交付逻辑架构
│   ├── images/ai-test-delivery-deployment.svg    # AI 测试交付部署拓扑
│   ├── images/multi-node-architecture.svg        # 多节点统一管理架构图（PolarStar 中心化管理面）
│   ├── cli.md                         # starctl 命令、认证与自动化示例
│   ├── automation.md                  # 自动化工作流实战（CLI 命令清单）
│   ├── automation/README.md            # 自动化 skill 目录、打包与模板
│   ├── automation/SKILL.md             # 直连 LightStar 节点自动化 skill
│   ├── automation/polarstar-env/SKILL.md  # PolarStar ENV 打包 skill
│   ├── dashboard.md                   # Dashboard 英文指南（LightStar 节点 + PolarStar 管理面）
│   ├── dashboard.zh-CN.md             # Dashboard 中文指南（LightStar 节点 + PolarStar 管理面）
│   ├── ai-native-test-delivery.md     # AI 原生测试与交付平台架构设计
│   ├── automation-multi-node.md       # 多节点自动化与拓扑环境（Phase C 已实现）
│   ├── vxlan-mesh.md                  # VXLAN Mesh 与水平分割实现说明
│   ├── multi-node-management.md       # 多节点统一管理设计（PolarStar 中心化管理面，设计稿）
│   ├── multi-node-mvp.md              # 多节点管理 MVP（PolarStar 最小进程，已实现）
│   ├── capability-gaps.md             # 能力补齐建议与下一步优先级
│   └── product-roadmap.md             # 产品方向、阶段目标与后续规划
├── docker/README*.md                  # 容器部署、升级与存储迁移
├── dist/README*.md                    # 原生二进制安装
├── deploy/k8s/README*.md              # Kubernetes 部署示例
├── tests/README*.md                   # 端到端测试配置与覆盖范围
├── python/README.md                   # Python SDK（自动化 API 客户端）
├── misc/example/                     # KVM、NFS 与嵌套虚拟化示例
├── misc/playbook/readme*.md           # Ansible 部署与升级
└── pkg/hoster/README*.md              # hoster 包说明
```

首次阅读建议从项目总览进入，再读[架构说明](architecture.md)，根据使用方式选择
[Dashboard 指南](dashboard.zh-CN.md)或 [CLI 指南](cli.md)。要把 LightStar 接进
CI，直接从[自动化工作流实战](automation.md)开始；要把 LightStar 事实层接入
AI 控制循环，读[AI 原生测试与交付架构](ai-native-test-delivery.md)；要规划多节点
部署与统一管理，读[多节点统一管理设计](multi-node-management.md)（设计稿，部分能力
已由 PolarStar 实现；中心化管理面为 PolarStar），并先看[多节点管理 MVP](multi-node-mvp.md)
的交付切片；VXLAN 共享网络的实现细节见 [VXLAN Mesh 实现说明](vxlan-mesh.md)。要判断 AI 自动化测试产品化之后的下一批能力优先级，读
[能力补齐建议](capability-gaps.md)。部署和测试文档分布在对应目录，链接见下表；
产品路线图包含规划内容，当前架构以架构说明和代码为准。

## 项目文档

| 文档 | 简体中文 | English |
| --- | --- | --- |
| 项目总览 | [README.md](../README.md) | [README.en.md](../README.en.md) |
| 架构说明 | [docs/architecture.md](architecture.md) | 无英文版本（仅有中文） |
| Dashboard 指南（LightStar 节点 + PolarStar 管理面） | [docs/dashboard.zh-CN.md](dashboard.zh-CN.md) | [docs/dashboard.md](dashboard.md) |
| starctl CLI 指南 | [docs/cli.md](cli.md) | 无英文版本（仅有中文） |
| 自动化工作流实战 | [docs/automation.md](automation.md) | 无英文版本（仅有中文） |
| 自动化 skill 目录与打包 | [docs/automation/README.md](automation/README.md) | 无英文版本（仅有中文） |
| 直连 LightStar 节点自动化 skill | [docs/automation/SKILL.md](automation/SKILL.md) | 无英文版本（仅有中文） |
| PolarStar ENV 自动化 skill | [docs/automation/polarstar-env/SKILL.md](automation/polarstar-env/SKILL.md) | 无英文版本（仅有中文） |
| VXLAN Mesh 实现说明 | [docs/vxlan-mesh.md](vxlan-mesh.md) | 无英文版本（仅有中文） |
| AI 原生测试与交付架构 | [docs/ai-native-test-delivery.md](ai-native-test-delivery.md) | 无英文版本（仅有中文） |
| 多节点统一管理设计（PolarStar 中心化管理面，设计稿） | [docs/multi-node-management.md](multi-node-management.md) | 无英文版本（仅有中文） |
| 多节点管理 MVP（PolarStar，最小可用版本） | [docs/multi-node-mvp.md](multi-node-mvp.md) | 无英文版本（仅有中文） |
| 多节点自动化与拓扑环境（Phase C 已实现） | [docs/automation-multi-node.md](automation-multi-node.md) | 无英文版本（仅有中文） |
| Python SDK | [python/README.md](../python/README.md) | 无英文版本（仅有中文） |
| 能力补齐建议（LightStar / PolarStar） | [docs/capability-gaps.md](capability-gaps.md) | 无英文版本（仅有中文） |
| 产品路线图 | [docs/product-roadmap.md](product-roadmap.md) | 无英文版本（仅有中文） |
| 容器与迁移指南 | [docker/README.zh-CN.md](../docker/README.zh-CN.md) | [docker/README.md](../docker/README.md) |
| 二进制安装指南 | [dist/README.zh-CN.md](../dist/README.zh-CN.md) | [dist/README.md](../dist/README.md) |
| 端到端测试场景 | [tests/README.zh-CN.md](../tests/README.zh-CN.md) | [tests/README.md](../tests/README.md) |
| Kubernetes 部署 | [deploy/k8s/README.zh-CN.md](../deploy/k8s/README.zh-CN.md) | [deploy/k8s/README.md](../deploy/k8s/README.md) |
| KVM 示例 | [misc/example/README.zh-CN.md](../misc/example/README.zh-CN.md) | [misc/example/README.md](../misc/example/README.md) |
| NFS 示例 | [misc/example/nfs/setup.zh-CN.md](../misc/example/nfs/setup.zh-CN.md) | [misc/example/nfs/setup.md](../misc/example/nfs/setup.md) |
| 嵌套虚拟化示例 | [misc/example/vmonvm.zh-CN.md](../misc/example/vmonvm.zh-CN.md) | [misc/example/vmonvm.md](../misc/example/vmonvm.md) |
| Ansible playbook | [misc/playbook/readme.zh-CN.md](../misc/playbook/readme.zh-CN.md) | [misc/playbook/readme.md](../misc/playbook/readme.md) |
| hoster 包说明 | [pkg/hoster/README.zh-CN.md](../pkg/hoster/README.zh-CN.md) | [pkg/hoster/README.md](../pkg/hoster/README.md) |

`docs/architecture.md`、`docs/cli.md`、`docs/ai-native-test-delivery.md`、
`docs/automation-multi-node.md`、`docs/vxlan-mesh.md`、`docs/capability-gaps.md`、
`docs/multi-node-management.md`、`docs/multi-node-mvp.md` 和
`docs/product-roadmap.md` 目前只有简体中文版本，没有对应的英文文件。各篇文档顶部提供可跳转的章节目录。

## 未翻译的第三方上游文档

以下文档来自第三方上游项目，保持其上游语言，不提供中文翻译：

- noVNC 控制台资源：`pkg/http/static/console/README.md` 及其 vendor 目录中的
  上游 README（如 `pkg/http/static/console/vendor/browser-es-module-loader/README.md`、
  `pkg/http/static/console/vendor/pako/README.md`）。
- SSHy WebSSH 客户端：`pkg/http/static/sshy/README.md`。
- spice-html5 学习资料：`misc/learn/spice-html5/src/thirdparty/browser-es-module-loader/README.md`。
- Go 依赖 vendor 目录中的 README：`vendor/github.com/beevik/etree`、
  `vendor/github.com/gorilla/mux`、`vendor/github.com/satori/go.uuid`、
  `vendor/gopkg.in/yaml.v2` 等。

`pkg/compute/README.md` 是空文件，无需翻译。

## 翻译约定

- 命令、代码围栏、URL、路径、API 名称、镜像链接和表格保持原样，不翻译。
- 正文使用简体中文技术表述，术语在各文档间保持一致。
- 中文文档中的站内链接优先指向对应的中文文档；外部链接和图片链接保持不变。
- 英文文档保留原文，仅增加语言切换链接，不替换或删除英文内容；根目录英文 README 以 `README.en.md` 保存。
