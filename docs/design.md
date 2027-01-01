# Atlas 架构

> 本文是 Atlas 顶层设计的权威说明，规定包职责、数据流转与跨包约束；桌面端的视觉系统、组件原语与交互细则见 [GUI 设计与交互规范](gui.md)。`protocol` 的线上格式尚未稳定；数据库格式自版本 1 起向后兼容，表结构变更通过迁移升级，不要求用户删库。

Atlas 的会话核心只有一组对外接口 `protocol.Service`。桌面 GUI 经 `hub` 路由层同时接入内置 `core` 与外部 ACP Agent；后续暴露 Atlas 自身的 ACP、WebSocket 服务端适配层同样复用这组接口。

## 核心前提

- 多入口与多后端共享协议：桌面 GUI 经 `hub` 统一访问内置 `core` 与外部 ACP Agent；向外暴露 Atlas 核心的 ACP 与 WebSocket 适配层按同一组 `protocol` 接口预留。
- 本地无权限审核：内置工具直接在工作目录执行；接入外部 ACP Agent 时同样不引入权限审批，`session/request_permission` 一律自动批准，且不向外部 Agent 暴露客户端文件或终端能力。
- 单会话单轮且归属会话：同一会话同一时刻最多运行一轮；一轮归会话所有，客户端断开或取消订阅不中止运行，只有 `CancelTurn` 与进程退出会中止。
- 进程内多订阅、进程间冲突检测：同一进程内多个客户端可同时订阅同一会话并收到全部更新；不同进程可同时打开同一数据库，但不支持并发写入同一会话，后写入者得到 `ErrConflict` 且该会话在本进程内失效。
- 消息不可变：消息值创建后任何人不得修改，不依赖深拷贝保证。
- 持久化优先：所有状态推进遵守「先写库，再改内存，最后推送订阅者」的顺序。

## 用语

| 用语 | 含义 |
| --- | --- |
| 会话（session） | 用户与 Agent 之间的一段对话，拥有独立的工作目录、配置、历史、上下文与运行状态 |
| 一轮（turn） | 从一条用户消息开始到 Agent 回答完毕的过程，期间可多次请求模型、执行工具并接收插入的用户消息，结束时给出停止原因 |
| 用户消息 | 用户发给 Agent 的消息（文本、图片或技能调用）；方法名中的 `Prompt` 专指用户消息，系统提示词一律写 `SystemPrompt` |
| 系统提示词 | `systemprompt` 按工作目录组装、放在每次模型请求最前面的指令，来自 `~/.atlas/AGENTS.md` 与各级目录的 `AGENTS.md` |
| 系统提示词快照 | 系统提示词变化时记入历史的记录，只用于判断是否需要追加新快照，不进入上下文 |
| 通知（notice） | 仅面向人的提示记录（如压缩失败、达到请求上限），记入历史且回放可见，不进入上下文 |
| 订阅者 / 更新 | 订阅了会话的连接，以及核心通过 `Subscriber.Receive` 推送给它的视图变化 |
| 事件（event） | `agent` 循环交给调用方的流式回调，仅在 `core` 内部使用并转换为更新 |
| 压缩（compaction） | 将较早上下文替换为结构化摘要，原始消息仍完整留在历史中 |
| 增量摘要块 | 位于上下文前端的不可变历史摘要块，记录覆盖的原文序号区间，避免反复重写旧摘要，超块数或预算上限时再整体归并 |
| 工具结果折叠（mask） | 批量将较早轮次的大体积工具输出在上下文中替换为短占位提示（含 `atlas history tool` 回查指引），原记录在历史中不变 |
| 设置 / 偏好 | 设置指 `settings.json`、`auth.json` 与 `agents.json`（由 `config` 读写）；偏好指 `gui.json`（仅 `gui` 读写） |
| 配置项 | 会话对外暴露的可选参数（如模型、思考深度、`mode`、`speed` 或布尔开关），客户端据此绘制选择器 |
| 内置 Agent / 外部 Agent | 内置 Agent 是 Atlas 自有 `core`；外部 Agent 是经 ACP 协议（stdio）接入的第三方 Agent，在界面中统称「外部 Agent」 |
| 计划（plan） | Agent 在会话中推送的结构化步骤清单或 Markdown 计划，支持按标识更新与移除 |
| 定时任务 | 保存在 `schedule.json` 中的预设，由 `schedule` 读写、桌面端驱动，到点在指定目录新建内置任务会话并发送内容 |
| 会话类型 | 创建后不变：`interactive` 为用户发起的交互会话，`scheduled` 为定时任务触发的任务会话（带属主 `ownerId`），`subagent` 为由内置主会话异步派发的子代理会话（属主 `ownerId` 为父会话标识） |
| 会话整理 | 按完整会话标识保存的置顶、归档、单层自定义组和最近一轮的未读、异常标记。自定义组允许跨项目，每个会话最多归入一组 |
| 检查器 / 启动器 | 检查器是主区右侧承载子代理、更改、文件与终端的本地面板；启动器是全局搜索会话、操作与文件的面板 |
| 旁白（side chat） | 绑定在当前会话内存态的只读多轮并行对话，基于主会话上下文快照运行，不写入主历史与数据库 |
| 子代理（subagent） | 归属内置主会话的异步后台子会话（`session_type = "subagent"`），拥有独立上下文与持久化历史，完成后按事件驱动自动向父会话投递回报与唤醒 |

## 分层

```text
cmd/atlas ───── 按平台构建标签拆分入口：桌面端（!ios && !android）建库、核心与 hub 并按需启 ws 服务端，交给 gui/desktop；移动端（ios || android）仅交给 gui/mobile 经 ws 客户端连桌面端
   │
   ├─► gui/desktop ───────────► protocol（接口与数据类型，不依赖内部包）
   │    ├─► gui/kit（共享主题、图标、Markdown/公式/Mermaid 与图片解码）
   │    │    └─► limuui（Mermaid 绘制与高亮适配，含 limuui/mermaid）
   │    ├─► workspace（纯 Go 工作区文件检索、读取与 Git 更改分析）
   │    └─► ws（控制启停、配对、设备管理与读取连接状态）
   ├─► gui/mobile ────────────► protocol、gui/kit、ws、imaging（零本地 core/store/hub/终端依赖）
   ├─► acp（预留服务端）───────┤        ▲
   ├─► ws（远程 WebSocket 适配）┘        │ 实现              tools ─► protocol（rawOutput 形状）
   │    └─► workspace（远程文件与更改只读 RPC）
   └─► hub（多后端路由与索引）──────────┤
         ├──► core ──► agent（不依赖内部包）
         │     ├────► llm ───► agent
         │     ├────► tools ─► agent
         │     ├────► store（不依赖内部包）
         │     ├────► config（不依赖内部包）
         │     └────► systemprompt ─► skills（不依赖内部包）
         ├──► acpclient（ACP 客户端）──► protocol、config、shellenv
         └──► config

cmd/atlas-cli ─ 独立只读 CLI（零 mygo/gui 依赖，产物 atlas）：history 回查（预留 acp、ws）
   └─► store、agent、config

cmd/icon ────── 生成应用图标与托盘图标的独立开发工具
```

| 包 | 职责与依赖边界 |
| --- | --- |
| `cmd/atlas` | 应用主入口，按构建标签拆分：桌面端（`main_desktop.go`）初始化数据库、`core`、`hub`、`ws.Server` 与 `gui/desktop`；移动端（`main_mobile.go`）只启动 `gui/mobile` |
| `cmd/atlas-cli` | 独立轻量 CLI 入口（产物 `atlas`，禁止依赖 `mygo`/`gui`），提供 `history` 只读回查与 `version`，预留 `acp`、`ws` 扩展 |
| `cmd/icon` | 独立开发工具，生成应用图标与托盘图标资源 |
| `protocol` | 对外接口（`Service`、`Subscriber`）与请求、响应、更新、能力、错误类型；只有数据定义，不依赖其他内部包 |
| `hub` | 实现 `protocol.Service`，按会话归属在 `core` 与外部 `acpclient` 实例间路由，聚合会话列表、统一管理内置和外部会话的整理信息、维护本地 ACP 会话索引并支持外部 Agent 配置热更新 |
| `acpclient` | 基于 `github.com/coder/acp-go-sdk` 的 ACP 客户端，托管单个外部 Agent 子进程、执行自动批准与本地 `next_turn` 队列，并将 ACP 协议与事件映射为 `protocol` |
| `core` | 实现 `protocol.Service`，内置会话运行时数据的唯一权威，负责会话生命周期、并发协调、持久化编排、事件到更新的转换与模型解析；不感知外部 Agent |
| `agent` | 消息与工具抽象、单轮执行循环、批处理工具结果折叠、增量压缩、`Fold` 规则与消息编解码；无状态，不做 IO，不感知具体工具 |
| `llm` | `agent.StreamFn` 实现（OpenAI Responses、OpenAI Chat Completions、Anthropic Messages）与按设置构造流函数的入口；`core` 只通过 `Supports` 与 `NewStream` 使用，不知道具体提供方 |
| `tools` | 无核心状态的本地工作区工具实现（`read`、`write`、`edit`、`shell`）与随包 `atlas` CLI 定位；为 `shell` 注入会话环境并前置 CLI 目录到 `PATH`；操作会话生命周期的核心编排工具（如 `subagent`）由 `core` 直接挂载 |
| `store` | SQLite 持久化（会话、消息、二进制）与只读查询入口；只存取不透明的记录正文与二进制，不解析消息 JSON |
| `config` | 读写 `settings.json`、`auth.json` 与 `agents.json`（含全局默认 `cache_ttl_seconds` 与 `subagent_max_requests`）；核心只读模型与运行配置，`hub` 读外部 Agent 配置，设置页负责保存 |
| `systemprompt`、`skills` | 按工作目录发现并加载技能与 `AGENTS.md`，分别组装主会话系统提示词（含子代理调度指引）与子代理系统提示词（含子代理角色说明、不含主会话调度指引） |
| `imaging`、`shellenv` | 图片校验缩放与 EXIF 转正；从登录 shell 读取子进程环境；供 `tools`、`acpclient`、`workspace` 与 `gui` 复用 |
| `workspace` | 纯 Go 工作区只读文件与 Git 更改引擎：目录列举、带 TTL 缓存的路径索引与模糊搜索、文本与按需缩放图片读取、Git 仓库探测、分支列表、多范围更改列表与单文件新旧内容/冲突/元信息读取（支持 `mtime/size` 与实时复算 `fingerprint` 跳过重传）；仅依赖 `imaging`、`shellenv` 与标准库（零 `mygo`/UI/`tools`/`agent` 依赖），由 `gui/desktop` 与 `ws` 服务端共同复用 |
| `schedule` | 定时任务类型、`schedule.json` 存取与触发判定；仅依赖标准库，由 `gui` 驱动，当前仅面向内置 Agent |
| `limuui` | 将 `limu` Mermaid 图表场景（线条、描边、文字、字体度量）与 `limuui/mermaid` 源码高亮适配到 MyGo 1.0 绘制接口的本地薄适配层；仅依赖 `limu` 与 `mygo`，供 `gui/kit` 与 `gui/desktop` 复用 |
| `gui/kit` | 桌面端与移动端共享的界面基础层：视觉 Token、配色方案、嵌入图标与 Material 文件类型图标映射、Markdown/公式（`untie`）/Mermaid（`limuui`）渲染、跨端 Markdown 文件链接/行内代码引用解析与安全分流、Markdown 内嵌图片来源识别与段落渲染、图片解码与亮暗棋盘格图片框、对话流状态机、按钮与输入原语/空态错误态/横幅/工具步骤/Diff/计划/输入卡/待发队列/上下文圆环与分段用量/配色色标/分段控件/渐隐边缘、左端省略路径标签、压缩目录树、文件树与更改树共享行内容、更改状态标与空态文案、路径与行号引用格式化、CSV 解析排序等共享组件与配置分组摘要逻辑；仅依赖 `protocol`、`imaging`、`limuui` 与 `mygo` |
| `gui/desktop` | 桌面客户端；会话功能只经 `protocol` 使用后端，禁止 import `core`、`agent`、`store`、`hub`、`acpclient`；复用 `gui/kit` 与 `workspace`，仅桌面端引入 `github.com/gvenusleo/mygo-pdf/pdf` 提供本地 PDF 预览（不进入 `gui/kit`、`gui/mobile` 与 `cmd/atlas-cli`），本地实现检查器（更改、文件、终端）、工作树隔离、定时任务驱动与设置窗口 |
| `gui/mobile` | 移动端远程控制客户端；仅经 `ws` 客户端与 `protocol.Service` 连接桌面端实例，禁止 import `core`、`agent`、`store`、`hub`、`acpclient`、`workspace` 及桌面终端插件；内嵌 JetBrains Mono 静态等宽字体用于代码与等宽文本（界面与正文维持系统默认字体），复用 `gui/kit` 按钮/输入/状态原语、文件图标、对话流、工具步骤、计划卡片、附着式待发队列、上下文圆环与用量详情、静默输入卡、原生分段控件与同心色标配色卡并适配移动端字号与触控热区，提供底部固定输入栏的新建会话空白主页、基于路由转场的独立全屏搜索页与设置页（扫码/一键粘贴配对码接入与外观设置）、原生顶层 Toast 视口（含撤销动作）、Mermaid 预览与源码切换浮层、发送失败未发草稿保留与外部 Agent 日志展开、冷启动防闪烁宽限期与加载延迟显现、滚动近顶自动加载更早历史、跟手拖拽的左侧会话抽屉栏（含目录平滑折叠、重名消歧、运行态/未读/错误状态、新建/会话/目录组长按操作菜单及二次删除确认）、从会话右侧滑出的全宽只读更改与文件抽屉（支持分段切换、多范围更改列表与统一合并 Diff、图片对比、目录树与服务端模糊搜索、文本/Markdown/CSV/图片预览、面向所有普通文件的流式下载缓存及「用其他应用打开」与「保存到本机」、代码/文件路径引用回填、对话流与旁白/文件预览内链接直达及行列/标题锚点定位）、工作目录/Agent/模型与思考深度/外部配置独立选择面板、纯图标复制、证书指纹钉扎 `wss://`、系统钥匙串凭据存储、回前台主动探活与前台静默退避重连恢复 |
| `acp` | 预留服务端远程/协议适配包，负责在 `protocol` 与 ACP 线上格式之间转换 |
| `ws` | 远程 WebSocket 服务端与客户端适配包，负责在 `protocol` 与 JSON/WebSocket 线上格式之间转换，并扩展纯 WS 工作区只读 RPC（`workspace.list/tree/search/read/changes/diff/branches/has_repos`）与 Per-Message Deflate 传输压缩，以及受同一鉴权保护的只读文件流式下载端点（`GET /file`），提供自签名 ECDSA TLS 证书与 SHA-256 指纹钉扎、一次性配对码换取单设备 Bearer 令牌（`/pair`）、设备元数据与服务端主机名握手同步、在线连接明细、设备重命名、单独断开（关闭码 `4004`）及设备撤销踢线（关闭码 `4003`）；仅依赖 `protocol`、`workspace`、标准库与 WebSocket 库，客户端实现 `protocol.Service` |

## 核心数据流转

### 会话列表与整理

- `ListSessions` 的交互会话快照包含整理信息。`OrganizeSession` 按字段更新，持久化后通过 `SessionListUpdate` 通知各端刷新。置顶、归档与分组不改变会话更新时间，不调用外部 Agent 的删除接口，也不处理工作树。运行中禁止归档。
- 一轮结束后记录未读与异常，客户端查看结果后确认已读。两端共享同一份标记，重新连接时从快照恢复。定时任务和子代理仍通过各自的入口查看。
- 桌面端与 `ws` 服务端复用 `workspace` 的仓库与工作树识别逻辑，移动端直接使用服务端返回的项目归属和分支。普通目录按工作目录归组。
- `gui/kit` 根据会话快照生成分组、筛选结果和详情摘要。分组方式、排序、显示密度和折叠偏好由各端独立保存，临时筛选不改变手动顺序。归档会话可单独查看、搜索和恢复。

### 一轮的时序

```text
客户端                   core                                  agent.Run           store
SendPrompt ───────────► 受理：独占会话，预检，取 Input 快照
                        推送 run_state{running}
◄── Receive ◄─────────┤
◄── 已受理 ◄──────────┘
                        agent.Run(ctx, in, user, emit) ──────► 请求模型 / 执行工具
                        MessageEnd(user)：
                          未落库会话在此建库并写系统提示词快照 ────────────────────► Create
                          带期望序号追加记录 ──────────────────────────────────────► Append
                          Fold 进内存上下文
◄── Receive ◄─────────  推送 user_message_chunk
◄── Receive ◄─────────  流式增量 → agent_message_chunk / tool_call_update …
                        MessageEnd(mask / compaction / assistant / tool_result)：
                          先写库，再 Fold 改内存，最后推送更新
                        结束：有待发队首则交接下轮，否则释放占用
◄── Receive ◄─────────  推送 run_state{idle, stopReason}
```

设置、数据与状态各只有一条流转路径：

- **设置**：`settings.json` 与 `auth.json` 仅在加载会话、切换配置或发送前发现无可用模型时由 `core` 读取，结果进入会话的模型配置与 `cacheTTL`。只有设置页写入设置文件，保存后由 `gui` 对已打开会话再调 `OpenSession` 刷新配置项与缓存失效时间。
- **数据**：历史只在消息定稿时写库，内存上下文只由 `agent.Fold` 推进，客户端视图只由 `protocol` 响应与更新推进。
- **状态**：运行态与待发队列分别经 `run_state` 与 `prompt_queue_update` 按版本推送。

### 历史、上下文与 `Fold`

历史是会话发生过的全部只追加记录，唯一权威是数据库 `messages` 表；上下文是发给模型的历史投影，唯一构造规则是 `agent.Fold`，在三处共用：循环推进工作副本、核心保存记录后推进内存上下文、加载会话时从 `context_from` 重放历史。

- **常规与跳过**：用户消息、正常结束的助手消息、工具结果与子代理完成通知（`subagent_notification`）按序追加；系统提示词快照、通知以及失败或取消的助手消息不进上下文。
- **工具结果折叠（`mask`）**：追加 `kind = "mask"` 记录而不改原始 `tool_result`。`Fold` 将上下文中对应 `ToolCallID` 的工具结果替换为短占位文本，并将此前助手消息用量标为过时以便重新估算；`mask` 记录本身不发给模型，也不向界面推送。
- **增量摘要块（`compaction`）**：优先只把现有摘要块之后到切分点的新增消息压成新块并追加在前缀后，压缩记录同时携带先前活跃块快照（`Prior`）、保留消息条数（`Kept`）及本段序号区间（`FromSeq`/`ToSeq`）。核心将 `context_from` 更新为保留段第一条的序号；重开会话只需从 `context_from` 起依次 `Fold`，即可还原与运行中完全一致的摘要前缀、折叠状态与保留消息。

## 模块边界与契约

### `protocol`

`Service` 是单连接的请求入口，全部方法为请求加响应（无单向客户端通知），具体签名、字段与错误定义见 [internal/protocol](../internal/protocol)。操作会话自身的方法以 `Session` 为宾语，其余以操作对象为宾语并携带 `sessionId`；没有返回体的方法只返回 `error`。

- **订阅边界**：`SendPrompt`、`CancelTurn`、队列操作、`SendSidePrompt`、`CancelSideTurn`、`ClearSideChat`、`StopSubagent`、`FlushSubagentResults`、`SetConfigOption`、`CloseSession` 仅对当前连接已订阅的会话有效；`DeleteSession`、`RenameSession`、`ListHistory`、`ListUserMessages` 可直接按会话标识调用。
- **实时与回放同源**：后端用同一套更新结构承载流式增量与历史回放；打开会话在同一临界区订阅并记录历史边界，客户端先读历史再衔接实时更新。
- **多 Agent 与能力声明**：`Service` 提供 `ListAgents`、`ReconnectAgent`、`AuthenticateAgent`、`ReloadAgents`、`TestAgent` 与按需查询订阅额度的 `GetAgentQuota`（返回对齐 ACP `quota/status` 的 `QuotaPool`/`QuotaMeter` 结构，涵盖百分比窗口、限额计量与纯余额）；`NewSessionRequest` 携带 `AgentID`（空表示内置 Atlas），`SessionInfo` 与 `SessionState` 携带 `AgentID`、`AgentName` 与 `Capabilities`（分页、重命名、删除、插队与下一轮排队、可重载、图片、压缩、订阅额度、旁白、子代理），`SessionInfo` 另携带当前进程内的运行态 `Running`（内置会话含运行中主轮或活跃子代理），客户端按能力降级而不硬编码判断后端种类。`Usage` 除已用与窗口总量外，可选携带自动压缩预留量与分类明细（系统提示词、技能、工具、消息），外部 Agent 未提供分类时留空。
- **子代理通道**：`Service` 提供 `StopSubagent`（单停指定子代理或空标识停全部）与 `FlushSubagentResults`（解除暂缓唤醒并立即交付待处理回报）；`SessionState` 携带当前会话的子代理快照（`Subagents`，含全部运行中与至多 `50` 条最近结束的子代理摘要、待投递数量与暂缓自动唤醒标记），子代理状态变化、移除与 250ms 尾沿合并进展经增量 `SubagentUpdate` 推送，子代理完成回执经 `SubagentResultChunk` 实时推送与历史回放。客户端按需经既有 `OpenSession`/`ListHistory`/`CloseSession` 只读订阅与观察 `subagent` 子会话，对子会话的直接写入与配置/重命名/删除请求一律返回 `ErrUnsupported`；不支持子代理的后端返回 `ErrUnsupported`。
- **旁白通道**：`Service` 提供 `SendSidePrompt`（返回已激活的运行态，拒绝图片块）、`CancelSideTurn` 与 `ClearSideChat`；`SessionState` 携带当前会话内存中的旁白快照、代次与序号水位及运行态（`SideChat`），实时增量、定稿、运行态变化与清空经带 `Gen`/`Seq` 水位的 `SideChatUpdate` 推送给订阅者，用于重开去重与代次收敛。不支持旁白的后端（如当前外部 ACP Agent）返回 `ErrUnsupported`。
- **配置项、工具与计划**：`ConfigOption` 支持通用 `Category`（如 `mode`、`model`、`thought_level`、`speed`、`model_config`）与 `Type`（`select`、`boolean`）；`ToolCallUpdate` 支持增量更新标题、类型与 `Locations`，`ToolCallContent` 支持文本/图片、`diff` 与 `terminal`；新增 `PlanUpdate`（支持条目清单、Markdown 与移除）及鉴权状态字段。`Subscriber.Receive` 由后端同步调用且必须快速返回，远程适配包需自行维护有界队列与断连恢复。

### `hub` 与 `acpclient`

`hub` 面向 `gui` 暴露统一的 `protocol.Service`，将内置 `core`（默认后端，`AgentID = ""`）与各已启用的外部 ACP Agent 聚合在同一套会话空间中：

- **标识与路由**：内置会话维持原 UUID；外部会话编码为 `acp:<agentId>:<remoteSessionId>`，`hub` 按前缀分发请求并将各后端通知汇聚到上层订阅者。内置会话的定时任务、工作目录检查与历史查询路径保持不变。
- **懒启动与本地索引**：每个启用的外部 Agent 懒启动单个共享子进程（通过 `shellenv` 继承登录 shell 环境并叠加配置中的 `env`），应用启动时不拉起外部进程。`hub` 维护 `~/.atlas/acp-sessions.json` 本地会话索引，仅在外部会话实际发出首条消息或同步远端 `session/list` 后落盘；启动时直接合并内置会话与本地索引返回侧栏，待外部进程激活后再异步同步远端列表。
- **ACP v1 协议映射**：`acpclient` 基于 `github.com/coder/acp-go-sdk` 对接 ACP v1 规范。初始化时不声明 `fs`、`terminal`、`elicitation` 客户端能力（对应回调统一返回 `-32601`）；收到 `session/request_permission` 按 `allow_always` > `allow_once` > 首个允许项自动批准。阻塞式的 `session/prompt` 由 `acpclient` 异步执行并按 `RunStateUpdate` 推送状态，取消时联动 `session/cancel`；本地维护 `next_turn` 待发队列（`InTurnQueue = false`）。按 Agent 能力对接 `session/list`、`session/load`（缓冲并合并重放分片，供 `ListHistory` 与 `ListUserMessages` 内存分页查询）、`session/resume`、`session/close`、`session/delete`、`session/set_title`、`session/set_config_option`、`session/set_mode`、`auth/status`、`authenticate`，以及 `compaction_update`、`notice`、`usage_update`、`plan`/`plan_update`/`plan_removed` 等更新；对支持订阅额度查询的 Agent，优先走 ACP 标准的 `agentCapabilities.quota`、`quota/status` 与 `quota/status_update`（未声明协议能力时对 Antigravity 回退 CLI `usage --json`），在客户端内做账号级短期缓存、并发合并并在轮次结束后标脏；同时经 `AgentInfo` 与 `AgentStateUpdate` 向客户端同步连接后发现的动态能力与订阅名称（优先提取会话响应 `_meta` 中的订阅名称，缺省回退 `auth/status` 与 `auth/status_update` 活跃账号的 `label`，在断连、关闭、重新鉴权或启动配置变更时清空，并以连接与代次防过期响应回写）。
- **鉴权、断连与热更新**：检测到 `auth/status` 需登录或 `-32000` 鉴权错误时，向上游报告鉴权方式（区分客户端直调 `authenticate` 与终端登录方式）；子进程异常退出时结束名下运行、保留 stderr 尾部诊断并允许按需重连。设置页保存 `agents.json` 后经 `ReloadAgents` 增量启停对应客户端，表单测试通过临时 `TestAgent` 执行带超时的 `initialize` 探测。

### `core`

`core` 维护进程内已加载的会话表，按会话标识串行协调打开、关闭、删除与卸载，避免单会话加载阻塞其他会话。

- **加载与模型解析**：新会话仅存在于内存，首条用户消息落库时才创建数据库记录并写入系统提示词快照；已有会话先检查工作目录，再从 `context_from` 重放上下文，系统提示词变化时追加新快照。模型按「上次保存 → 默认模型 → 首个可用」解析，思考深度不兼容时回退到模型默认档。
- **单轮运行与技能展开**：受理前校验工作目录与可用模型；单独发送 `/compact` 触发手动压缩；其余消息中以空白或边界分隔的 `/技能名` 展开为独立内容块（带引号的文件引用不触发技能识别），仅自动追加的技能块记录技能名供回放展示。单轮固定 `MaxRequests = 200`，工具内 panic 收敛为错误结果，其余 panic 以错误结束该轮并卸载失效会话。
- **待发队列**：待发项仅存在于当前进程，实际发送时才落库。空闲时立即发送；运行中可按 `in_turn`（插在本轮下一次请求前）或 `next_turn`（自然结束后按序交接下一轮）排队，手动压缩期间允许排下一轮。修改、删除与领取在同一会话锁内按版本校验；异常、取消、达到上限或压缩失败时暂停自动发送并保留未发项。
- **子代理运行**：`core` 为内置非子代理会话装配单一 `subagent` 工具（支持 `start`/`send`/`stop`/`list`），子代理复用父会话工作目录、模型、思考深度、工作区指令、技能与基础工具（剔除 `subagent` 禁止嵌套递归），并使用独立的子代理系统提示词（不含主会话调度指引，明确后台子代理角色与汇报约定），持久化为 `session_type = "subagent"`、`owner_id = parentID` 的独立子会话，权威运行状态与步数/耗时/错误摘要写入 `sessions.meta`（冷加载时未落终态的 `running` 归一化为 `stopped`），默认单父会话最多 `6` 个同时运行中子代理，单轮请求上限取 `subagent_max_requests` 默认 `200`（`0` 不限）。`start` 与 `send` 均非阻塞立即返回（运行中 `send` 经 `in_turn` 注入且异常结束时如实汇报作废指令，已结束 `send` 同步父会话当前模型与系统提示词并基于历史上下文异步续跑）；子代理自然结束（完成、达上限或失败）后回报入父会话待投递队列，父会话运行中经 `PollSystem` 立即注入、空闲时经 `300ms` 短防抖合并后自动起轮唤醒；连续自主唤醒上限为 `8` 轮（显式用户交互重置），达限或父会话因主动取消/出错停下时置暂缓唤醒标记，新到达回报留待用户下条消息一并带入或经 `FlushSubagentResults` 手动交付（手动 `/compact` 不解除暂缓）；无人值守的定时任务异常结束时直接收尾子代理而不永久滞留；手动 `stop` 与 `StopSubagent` 不触发反向唤醒；`CancelTurn` 仅停主轮不误杀后台子代理；父会话失效、删除与进程关闭时同步中止并等待活跃子代理收尾再级联清理。
- **旁白运行**：与主会话并行运行，不占用主会话运行锁、不写库、不推进主会话上下文与用量。首次发起旁白时拍摄主会话当前上下文快照，后续追问在同一快照上续接以复用提示词缓存；工具定义与系统提示词原样复用主会话，执行层硬拦截 `write`、`edit` 与 `subagent`、放行只读工具与 `shell`（`shell` 由首条旁白提示词约束禁写，不做操作系统级沙箱），拒绝图片块且为内存旁白历史设体积上限；单轮上限 `15` 次请求且不触发压缩与队列；主会话失效时同步中止并广播旁白终态；`ClearSideChat` 递增代次、取消在途旁白并清空快照与内存历史，在途旁白协程全部退出前会话不卸载也不允许删除或并发重入。
- **卸载条件**：会话无订阅者、主会话与旁白均空闲（含无收尾中的旁白协程）、无活跃子代理与待投递子代理回报且队列为空时从内存卸载。

### `agent` 与 `llm`

`agent` 接收不可变 `Input` 快照并运行，不持有会话状态，也不修改调用方切片：

```go
type Input struct {
	Model                     Model
	Thinking                  ThinkingLevel
	SystemPrompt              string
	Tools                     []Tool
	Messages                  []Message
	MaxRequests               int
	CacheTTL                  time.Duration
	DisableContextMaintenance bool
	ReadModel                 func() (Model, ThinkingLevel)
	PollSystem                func(ending, atLimit bool) (messages []SystemMessage, waiting bool)
	PollPrompts               func(acceptsImages, ending, atLimit bool) (prompts []UserMessage, waiting bool)
	CompactionRange           func(start, end int) (fromSeq, toSeq int64)
	Now                       func() time.Time
}
```

- **批处理工具结果折叠**：请求前先评估折叠，只在冷缓存（空闲达到全局 `CacheTTL` 或切换模型）或上下文达到软水位（70% 窗口或接近预留上限）且净节省达标时成批触发。跳过含图片的结果与上下文内重复出现的 `ToolCallID`；若本轮允许预压缩且折叠后仍需立即压缩，则跳过折叠直接交给压缩以保留原文首尾细节。
- **增量摘要与超限恢复**：手动压缩优先保留最近完整轮次，工具调用与其结果保持成对；当摘要块数达到上限（6 块）、估算总量超过预算，或发生上下文超限恢复时，将已有摘要块一并归并为单块。摘要请求自身超限时优先保留最近任务的用户原文并逐轮缩减输入；重发与摘要重试均有次数上限。
- **流适配边界（`llm`）**：支持 OpenAI Responses、OpenAI Chat Completions 与 Anthropic Messages 三种协议；保留历史正文与工具调用对，仅向生成推理项的同一模型回传原始推理项或思考签名，按各协议真实口径归一化 token 用量（OpenAI 扣除缓存项，Anthropic `input_tokens` 已为净输入）；带序号区间的摘要块附带 `atlas history` 区间回查提示，子代理完成通知（`subagent_notification`）在三套协议线格式上均映射为带 `<subagent_notification>` 标记的 `user` 输入块，并清洗头部控制字符与尖括号、转义正文内嵌的闭合/开启标记以防定界符注入。

### `store` 与本地数据

SQLite 表结构、索引与约束以 [internal/store/schema.go](../internal/store/schema.go) 的 `schemaSQL` 为唯一权威（当前 `user_version = 3`），核心由三张表组成：

| 表 | 职责与约束 |
| --- | --- |
| `sessions` | 会话元信息、`last_seq`、`context_from`、`session_type`、`owner_id` 与不透明 JSON 对象列 `meta`；`Append` 用 `last_seq` 乐观锁检测跨进程写冲突 |
| `messages` | 只追加的历史记录（`session_id`、`seq`、`kind`、`body`）；`body` 为合法 JSON 对象，但 `store` 不解析内容 |
| `blobs` | 按 `(session_id, hash)` 去重存储图片等二进制，随会话外键级联删除；由 `core` 入库前外置、读出时按需还原 |

- **迁移与只读模式**：全新建库直接执行 `schemaSQL`，旧库在单事务内按 `migrations` 逐版升级，两条路径得到的结构必须一致，遇到更新的版本报错。`OpenReadOnly` 以只读与 `query_only` 打开已有库，校验版本在 `[1, schemaVersion]` 内，绝不建空库或执行迁移，并提供不依赖 v2 列的 `Exists`、按 `kind` 分页的 `RangePage` 与流式扫描 `ScanRange`/`ScanKind`。
- **配置与偏好文件（`~/.atlas/`）**：

| 文件 | 读写归属 | 用途 |
| --- | --- | --- |
| `atlas.db` | `store`（`core` 读写，`atlas-cli` 只读） | 会话与历史数据库（WAL 模式） |
| `settings.json`、`auth.json` | `config`（`core` 只读，`gui` 设置页保存） | 模型服务、默认模型与思考深度、全局 `cache_ttl_seconds` 与 `subagent_max_requests`、API Key 凭据 |
| `agents.json` | `config`（`hub` 只读，`gui` 设置页保存，权限 `0o600`） | 外部 ACP Agent 配置列表（标识、名称、命令、参数、环境变量、启停）与默认 Agent |
| `acp-sessions.json` | `hub` | 已使用或已同步的外部 ACP 会话本地索引（标识、归属 Agent、目录、标题、更新时间与可重载标记） |
| `session-organization.json` | `hub` | 内置与外部交互会话的置顶、归档、自定义组与最近一轮未读、异常标记 |
| `AGENTS.md` | `systemprompt` 读取，`gui` 全局指令页保存 | 对内置 Atlas 会话生效的全局系统提示词 |
| `gui.json` | 仅 `gui` | 界面主题、配色、字体、工作树目录、托盘、侧栏分组、更改面板视图与远程访问监听偏好 |
| `schedule.json` | `schedule`（由 `gui` 驱动） | 定时任务配置；损坏时改名备份而不阻止启动 |
| `remote-tls.pem`、`remote-devices.json` | `ws`（桌面端初始化并经设置页管理，权限 `0o600`） | 桌面端远程访问自签名 TLS 证书私钥与已配对设备列表（含自定义名称标记、平台/机型/系统/应用版本、最近连接 IP 与令牌 SHA-256 哈希，不落盘明文令牌；损坏时改名备份而不阻止启动） |

### `cmd/atlas-cli`、`schedule` 与 `gui`

- **`cmd/atlas-cli`**：独立只读二进制（编译产物 `atlas`），按平台置于 `resources/<os>-<arch>/bin/` 随桌面应用打包签名。通过 `store.OpenReadOnly` 提供 `history list/search/show/tool`，输出受 10 KiB 上限保护并支持超长单行 `--byte-offset` 续读。
- **`schedule`**：只负责任务规则存取与触发点计算（本机时区、5 分钟容忍窗口、不重复触发）；由桌面进程定时轮询驱动，到点创建内置 `scheduled` 会话并发出内容。
- **`gui`**：桌面端（`gui/desktop`）与移动端（`gui/mobile`）共享 `gui/kit`，均只在主线程读写界面状态，后台请求结果经 `Window.Update` 回到主线程并在界面切换后丢弃过期结果。桌面端除经 `protocol` 驱动内置与外部会话外，本地实现检查器（只读 Git 更改对比、文件编辑器/预览含基于 `mygo-pdf` 的只读 PDF 查看、工作目录终端）、Git 分支与工作树隔离（分支切换与同工作树运行互斥）、当前可见会话按需挂载目录与 Git 监视器（切离或窗口隐藏到托盘时停止，切回或恢复显示时同步校验）、后台空闲会话回收（仅回收支持重载的会话，结合数量 LRU 上限、30 分钟空闲衰减与窗口隐藏托盘 10 分钟瘦身释放监视器、PDF 查看器与订阅，10 分钟卸载非当前挂载视图，并对因终端或草稿无法整体回收的后台空闲会话在 15 分钟后降级释放无密码只读 PDF 查看器，切回标签时自动按原页码恢复）、独立设置窗口（含 CLI 手动安装/卸载、远程访问与外部 Agent 管理）与内置更新；详细桌面交互与视觉标准见 [gui.md](gui.md)。移动端不运行本地 Agent 与 SQLite，不引入桌面终端插件与 `mygo-pdf`，仅通过 `ws.Client` 控制远端桌面实例，使用 `mygo.Secrets` 持久化配对凭据（地址、指纹与令牌）、`plugins/preferences` 持久化外观与抽屉分组折叠偏好，后台空闲会话按 LRU 回收（前台上限 5，退后台收紧至 1，保护不可重载外部会话与含未发草稿/附件/失败草稿/旁白草稿的会话），并在应用回前台或网络恢复时自动重连并经 `OpenSession` 与 `ListHistory` 追平会话状态。
- **Markdown 内嵌图片**由 `gui/kit` 按来源分流。网络图片由 MyGo 的 `ui/netimage` 按默认访问策略加载、去重和重试，跨会话共享内存缓存，并按 HTTP 缓存策略写入磁盘。回收单个会话时保留共享缓存。工作区图片由桌面端读取本地文件，移动端经 `ws.Client` 读取远端文件。两端用 `ui.NewAsync` 管理工作区图片的加载、取消和重试，视图卸载后释放引用，文档重载时重新读取。两类图片均通过 `ui.Image` 显示，沿用各端的大图预览。
- **系统终端中的 CLI**：由用户在设置中安装或卸载。macOS 和 Linux 使用指向随包 CLI 的符号链接。Windows 将随包 CLI 所在目录加入用户 `PATH`，排在旧版副本目录之前。卸载命令行工具时只移除 Atlas 添加的条目，Windows 安装包的卸载程序复用同一清理逻辑。各平台的 CLI 均随桌面应用原地更新。

## 测试策略与自动测试范围

全仓彻底禁用单元测试，只保留**端到端（E2E）黑盒测试**与**子包集成测试**两层，优先从最高层公开入口验证用户可见行为，减少内部实现耦合：

- **测试分层与黑盒约束**：测试默认使用外部测试包（`package xxx_test`），只通过公开接口与真实入口驱动，禁止直接断言私有字段或以内部 mock 拼接孤立单测；仅 `internal/core`（显式并发同步点测试）与 `internal/gui/{desktop,mobile}`（本地集成及仅测试编译的 `export_test.go`）保留同包测试辅助，避免为测试扩大生产导出面。除最外层不可控边界（本地 `httptest` 假模型服务、假 ACP 对端、临时目录与 Git 仓库、注入时钟或废纸篓回调）外，内部组件按真实路径装配。异步等待使用事件通知或带超时的状态轮询，禁止固定 `time.Sleep`，全量测试须可并行且通过 `-race`。
- **端到端（E2E）黑盒测试优先**：覆盖所有能从顶层入口观察到的产品行为，分为四条路径：无头应用全链路（`hub_test` 真实装配 `hub`、`core`、`acpclient`、`agent`、`llm`、`tools`、`store`、`config` 与 `skills` 验证完整会话、路由、工具、重试、压缩与冲突恢复）、独立命令行（`cmd/atlas-cli` 编译真实 `atlas` 二进制对真实数据库执行子命令并校验输出与分页截断）、桌面界面核心旅程（`desktop_test` 基于 `ui.NewTester` 驱动真实 `hub`/`core`/`httptest` 做黑盒语义、状态与 MyGo 响应式健康断言，不做像素比对；一次性外观核对的临时截图测试仍用完即删）、移动端界面核心旅程（`mobile_test` 基于 `ui.NewTester` 触控手势与安全区模拟，经真实 `ws.Server` 连接 `hub`/`core`/`httptest`，验证远程建连、页面过渡、侧栏长按菜单与全屏搜索、建会话流式回复、目录/Agent/模型与思考深度等独立选择器、取消、消息纯图标复制与断连重连追平）。
- **子包集成测试兜底**：仅用于端到端入口难以稳定触达或精准定位的子包边界，包括数据库结构迁移与只读兼容（`store`）、配置文件并发保存与损坏恢复（`config`、`schedule`）、外部协议流式适配与真实 stdio 子进程交互（`llm`、`acpclient`）、图片缩放与 EXIF 转正（`imaging`）、真实系统进程与文件系统集成（`git`、工作树、`shell`、排他重命名、CLI 软链安装与 Windows 注册表），以及需要显式同步点才能稳定复现的并发竞态窗口。

需要自动测试持续保证的核心契约：

- **持久化与迁移**：消息（含 `mask` 与带 `Prior`/序号区间的增量压缩）跨会话持久化往返与旧记录兼容；`store` 的建库/迁移结构一致性、v1/v2 只读打开与分页扫描、追加冲突、`context_from` 与 blob 去重；压缩与遮蔽后重开会话的上下文一致性。
- **上下文折叠、压缩与重试**：软水位批处理遮蔽门槛与图片工具结果防误折叠、多块增量追加与达限（6 块）归并、普通回复与摘要请求的超限重试及用户原文保留、可重试 HTTP 5xx 故障自动重试、以及已取消半截助手回复在后续请求与摘要输入中的过滤（均经无头端到端黑盒链路验证）。
- **独立 CLI、工具与图片处理**：`atlas` 真实二进制的 `history list/search/show/tool` 在当前与 v1 数据库上的只读查询、续页参数、10 KiB 截断与 `--byte-offset` 拼接；多级 `AGENTS.md` 系统提示词组装顺序与真实 `write`/`edit`/`read`（文本切片与 PNG 读取）/`shell`（超时日志清理）；`imaging` 真实图片缩放、透明度格式选择与 EXIF 方向转正；CLI 安装与卸载时的符号链接归属校验及 Windows 用户 `PATH` 注册表保留。
- **单轮并发与队列**：跨进程写冲突使会话失效与重开恢复；一轮与连接解耦、`CancelTurn`、多订阅者分发、未订阅返回 `ErrNotFound`、忙碌立即发送返回 `ErrBusy`；待发队列按投递方式与版本串行处理及失败暂停；连续只读工具并发执行；单轮 `MaxRequests` 上限通知。
- **子代理通道**：无头端到端与 `ws` 集成验证异步 `start`/`send`（运行中 `in_turn` 注入与异常作废提示、结束后同步父模型并基于历史续跑）/`stop`/`list`、父运行中实时注入与父空闲 `300ms` 合并唤醒、连续自主唤醒预算（8 轮后暂缓）、取消主轮后暂缓唤醒（`/compact` 不误解暂缓）与 `FlushSubagentResults` 手动交付、单轮请求上限配置与并发上限（6）拦截、基于 `sessions.meta` 的历史状态与错误重载还原、按需只读订阅与写入拒绝、父会话运行中级联删除中止与清理，以及外部 ACP 会话按能力返回 `ErrUnsupported`；`llm` 集成测试覆盖三套协议的 `<subagent_notification>` 线格式映射与定界符转义，`atlas-cli` 覆盖子代理回报的列表、检索与详情展示，桌面与移动端 E2E 覆盖检查器/详情页订阅退订、切换防泄漏与运行脉冲。
- **旁白通道**：主会话运行中并行发起与取消旁白、原样复用工具声明且执行层硬拦截非只读工具（`write`/`edit`）与 `subagent` 并放行只读工具与 `shell`、旁白高水位与超限不触发压缩与工具折叠、旁白不污染主历史且多轮固定于首轮快照、运行中 `ClearSideChat` 代次屏蔽与快照刷新、跨连接与 `ws` 远程快照还原与清空同步、以及外部 ACP 会话按能力返回 `ErrUnsupported`。
- **桌面界面旅程与本地集成**：无头 GUI 下的实时流式对话与重开历史回放一致、多会话新建与切回隔离、同工作树运行中阻止切换分支与结束后切换、Git 更改检查器与文件面板加载、全局启动器检索及 MyGo 信号/副作用零告警；工作树移除与恢复记录校验、排他重命名、`gui.json` 与 `settings.json`/`auth.json`/`agents.json` 并发冲突保存与回滚。
- **外部 ACP 客户端与路由**：`acpclient` 与双工假 Agent 及真实 `os/exec` stdio 子进程间的初始化能力映射、连接探测、`session/request_permission` 自动批准、`session/prompt` 异步运行与取消、`next_turn` 本地队列、`session/load` 重放与分页合并、事件翻译、鉴权错误、崩溃 stderr 诊断尾部保留与断连重连、配额并发；`hub` 命名空间路由、会话聚合、本地索引持久化与配置热更新。
- **流式协议适配（`llm`）**：三种协议的流式工具参数分片拼接、推理块同模型回传与跨模型丢弃、Chat Completions 工具图片降级拆条、以及 Anthropic 角色交替归组与净输入用量口径。
- **定时任务**：跨日/跨周/跨月/夏令时与容忍窗口内的触发判定、`schedule.json` 往返与损坏改名，以及经无头 GUI 启动自动触发 `scheduled` 会话、回写 `LastRun` 与重启不重复触发的端到端闭环。

## 已知边界与预留扩展

- **会话列表与跨进程同步**：同进程内由 `core` 与 `hub` 经 `SessionListUpdate` 实时同步各连接（含桌面端与远程移动端）的会话列表与运行态，初始快照随 `ListSessions` 的 `SessionInfo.Running` 返回；跨进程间无实时通道，仅在写入时通过序号发现冲突；多个 App 进程并发运行可能重复触发定时任务。
- **运行与资源限制**：单轮仅限制模型请求次数（200 次），没有时长或费用上限；任何订阅者均可取消当前轮；`ListHistory` 仍内联返回历史图片数据；高频定时任务产生的历史会话目前仅随删除任务清理。
- **远程协议扩展（`acp`、`ws`）**：适配包负责向外部协议映射，不反过来污染 `protocol`。桌面端「设置 → 远程连接」默认关闭，开启后在局域网启用自签名 ECDSA TLS（`wss://`，证书持久化于 `~/.atlas/remote-tls.pem`）与单设备 Bearer 令牌鉴权（设备哈希表与元数据持久化于 `~/.atlas/remote-devices.json`）；移动端仅通过扫码或粘贴 5 分钟有效的一次性配对码（二维码或 `atlas-pair://v1` 文本串），经钉扎 TLS 的 `POST /pair` 上报真实设备信息（平台、机型、系统版本与应用版本）并换取设备令牌与桌面主机名，将凭据与证书指纹存入系统安全存储（`mygo.Secrets`），此后每次 WebSocket 握手双向同步设备元数据与桌面主机名以兼容既有配对设备升级。桌面端单独断开设备连接时以关闭码 `4004` 断开并取消在途下载（保留授权，客户端不触发后台自动重连，可手动重连），撤销设备授权时立即以关闭码 `4003` 断开该设备在线连接并取消在途下载。服务端维护有界推送队列（溢出以关闭码 `4001` 断开慢客户端）、单请求取消帧、在线连接明细与断连会话订阅清理，并启用 Per-Message Deflate 传输压缩，经同一条 WebSocket 连接提供只读工作区文件与 Git 更改扩展 RPC（`workspace.list/tree/search/read/changes/diff/branches/has_repos`，默认允许已授权客户端只读访问桌面文件与工作区，通过 `mtime/size`、实时 `fingerprint` 缓存校验、图片服务端预缩放与重操作并发限流控制流量与负载）；另经受同一 Bearer 令牌与钉扎 TLS 保护的 `GET /file` 提供只读普通文件流式下载（独立并发限流），避免经 WebSocket 传输大文件阻塞推送队列，供移动端流式落盘至版本化缓存目录并唤起系统打开或保存。
