# Atlas 架构

> 本文是 Atlas 顶层设计的权威说明，规定包职责、数据流转与跨包约束；桌面端的视觉系统、组件原语与交互细则见 [GUI 设计与交互规范](gui.md)。`protocol` 的线上格式尚未稳定；数据库格式自版本 1 起向后兼容，表结构变更通过迁移升级，不要求用户删库。

Atlas 的会话核心只有一组对外接口 `protocol.Service`，桌面 GUI 与后续的 ACP、WebSocket 适配层都只是它的客户端。

## 核心前提

- 多入口共享核心：桌面 GUI 位于进程内，ACP 与 WebSocket 适配层按同一组 `protocol` 接口预留。
- 本地无权限审核：工具直接在工作目录执行，不依赖客户端提供权限确认、文件或终端能力。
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
| 设置 / 偏好 | 设置指 `settings.json` 与 `auth.json`（由 `config` 读写）；偏好指 `gui.json`（仅 `gui` 读写） |
| 配置项 | 会话对外暴露的可选参数（模型与思考深度），客户端据此绘制选择器 |
| 定时任务 | 保存在 `schedule.json` 中的预设，由 `schedule` 读写、桌面端驱动，到点在指定目录新建任务会话并发送内容 |
| 会话类型 | 创建后不变：`interactive` 为用户发起的交互会话，`scheduled` 为定时任务触发的任务会话（带属主 `ownerId`） |
| 检查器 / 启动器 | 检查器是主区右侧承载更改、文件与终端的本地面板；启动器是全局搜索会话、操作与文件的面板 |

## 分层

```text
cmd/atlas ───── 组装桌面入口：打开库，建核心，交给 gui
   │
   ├─► gui ───┐
   ├─► acp ───┼─► protocol（接口与数据类型，不依赖内部包）
   └─► ws ────┘        ▲
                       │ 实现              tools ─► protocol（rawOutput 形状）
                     core ──► agent（不依赖内部包）
                       ├────► llm ───► agent
                       ├────► tools ─► agent
                       ├────► store（不依赖内部包）
                       ├────► config（不依赖内部包）
                       └────► systemprompt ─► skills（不依赖内部包）

cmd/atlas-cli ─ 独立只读 CLI（零 mygo/gui 依赖，产物 atlas）：history 回查（预留 acp、ws）
   └─► store、agent、config

cmd/icon ────── 生成应用图标与托盘图标的独立开发工具
```

| 包 | 职责与依赖边界 |
| --- | --- |
| `cmd/atlas` | 桌面应用入口，初始化数据库、核心与 `gui` |
| `cmd/atlas-cli` | 独立轻量 CLI 入口（产物 `atlas`，禁止依赖 `mygo`/`gui`），提供 `history` 只读回查与 `version`，预留 `acp`、`ws` 扩展 |
| `cmd/icon` | 独立开发工具，生成应用图标与托盘图标资源 |
| `protocol` | 对外接口（`Service`、`Subscriber`）与请求、响应、更新、错误类型；只有数据定义，不依赖其他内部包 |
| `core` | 实现 `protocol.Service`，会话运行时数据的唯一权威，负责会话生命周期、并发协调、持久化编排、事件到更新的转换与模型解析 |
| `agent` | 消息与工具抽象、单轮执行循环、批处理工具结果折叠、增量压缩、`Fold` 规则与消息编解码；无状态，不做 IO，不感知具体工具 |
| `llm` | `agent.StreamFn` 实现（OpenAI Responses）与按设置构造流函数的入口；`core` 只通过 `Supports` 与 `NewStream` 使用，不知道具体提供方 |
| `tools` | 本地工具实现（`read`、`write`、`edit`、`shell`）与随包 `atlas` CLI 定位；为 `shell` 注入会话环境并前置 CLI 目录到 `PATH` |
| `store` | SQLite 持久化（会话、消息、二进制）与只读查询入口；只存取不透明的记录正文与二进制，不解析消息 JSON |
| `config` | 读写 `settings.json` 与 `auth.json`（含全局默认 `cache_ttl_seconds`）；核心只读，设置页负责保存 |
| `systemprompt`、`skills` | 按工作目录组装系统提示词、发现并加载技能 |
| `imaging`、`shellenv` | 图片校验缩放与 EXIF 转正；从登录 shell 读取子进程环境；供 `tools` 与 `gui` 复用 |
| `schedule` | 定时任务类型、`schedule.json` 存取与触发判定；仅依赖标准库，由 `gui` 驱动，不碰核心 |
| `gui` | 桌面客户端；会话功能只经 `protocol` 使用核心，禁止 import `core`、`agent`、`store`；文件树、编辑器、更改对比、终端与工作树管理为本地功能 |
| `acp`、`ws` | 预留远程/协议适配包，负责在 `protocol` 与各自线上格式之间转换 |

## 核心数据流转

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

- **常规与跳过**：用户消息、正常结束的助手消息与工具结果按序追加；系统提示词快照、通知以及失败或取消的助手消息不进上下文。
- **工具结果折叠（`mask`）**：追加 `kind = "mask"` 记录而不改原始 `tool_result`。`Fold` 将上下文中对应 `ToolCallID` 的工具结果替换为短占位文本，并将此前助手消息用量标为过时以便重新估算；`mask` 记录本身不发给模型，也不向界面推送。
- **增量摘要块（`compaction`）**：优先只把现有摘要块之后到切分点的新增消息压成新块并追加在前缀后，压缩记录同时携带先前活跃块快照（`Prior`）、保留消息条数（`Kept`）及本段序号区间（`FromSeq`/`ToSeq`）。核心将 `context_from` 更新为保留段第一条的序号；重开会话只需从 `context_from` 起依次 `Fold`，即可还原与运行中完全一致的摘要前缀、折叠状态与保留消息。

## 模块边界与契约

### `protocol`

`Service` 是单连接的请求入口，全部方法为请求加响应（无单向客户端通知），具体签名、字段与错误定义见 [internal/protocol](../internal/protocol)。操作会话自身的方法以 `Session` 为宾语，其余以操作对象为宾语并携带 `sessionId`；没有返回体的方法只返回 `error`。

- **订阅边界**：`SendPrompt`、`CancelTurn`、队列操作、`SetConfigOption`、`CloseSession` 仅对当前连接已订阅的会话有效；`DeleteSession`、`RenameSession`、`ListHistory`、`ListUserMessages` 可直接按会话标识调用。
- **实时与回放同源**：核心用同一套纯函数把 `agent` 事件和已保存消息转换成更新；打开会话在同一临界区订阅并记录历史末尾序号，客户端先按边界读历史再衔接实时更新。
- **配置项与错误**：模型与思考深度由核心通过配置项下发（含图片支持与各模型可用档位），客户端不自备模型清单；`Subscriber.Receive` 由核心同步调用且必须快速返回，远程适配包需自行维护有界队列与断连恢复。

### `core`

`core` 维护进程内已加载的会话表，按会话标识串行协调打开、关闭、删除与卸载，避免单会话加载阻塞其他会话。

- **加载与模型解析**：新会话仅存在于内存，首条用户消息落库时才创建数据库记录并写入系统提示词快照；已有会话先检查工作目录，再从 `context_from` 重放上下文，系统提示词变化时追加新快照。模型按「上次保存 → 默认模型 → 首个可用」解析，思考深度不兼容时回退到模型默认档。
- **单轮运行与技能展开**：受理前校验工作目录与可用模型；单独发送 `/compact` 触发手动压缩；其余消息中以空白或边界分隔的 `/技能名` 展开为独立内容块（带引号的文件引用不触发技能识别），仅自动追加的技能块记录技能名供回放展示。单轮固定 `MaxRequests = 200`，工具内 panic 收敛为错误结果，其余 panic 以错误结束该轮并卸载失效会话。
- **待发队列**：待发项仅存在于当前进程，实际发送时才落库。空闲时立即发送；运行中可按 `in_turn`（插在本轮下一次请求前）或 `next_turn`（自然结束后按序交接下一轮）排队，手动压缩期间允许排下一轮。修改、删除与领取在同一会话锁内按版本校验；异常、取消、达到上限或压缩失败时暂停自动发送并保留未发项。
- **卸载条件**：会话无订阅者、空闲且队列为空时从内存卸载。

### `agent` 与 `llm`

`agent` 接收不可变 `Input` 快照并运行，不持有会话状态，也不修改调用方切片：

```go
type Input struct {
	Model           Model
	Thinking        ThinkingLevel
	SystemPrompt    string
	Tools           []Tool
	Messages        []Message
	MaxRequests     int
	CacheTTL        time.Duration
	ReadModel       func() (Model, ThinkingLevel)
	PollPrompts     func(acceptsImages, ending, atLimit bool) (prompts []UserMessage, waiting bool)
	CompactionRange func(start, end int) (fromSeq, toSeq int64)
	Now             func() time.Time
}
```

- **批处理工具结果折叠**：请求前先评估折叠，只在冷缓存（空闲达到全局 `CacheTTL` 或切换模型）或上下文达到软水位（70% 窗口或接近预留上限）且净节省达标时成批触发。跳过含图片的结果与上下文内重复出现的 `ToolCallID`；若本轮允许预压缩且折叠后仍需立即压缩，则跳过折叠直接交给压缩以保留原文首尾细节。
- **增量摘要与超限恢复**：手动压缩优先保留最近完整轮次，工具调用与其结果保持成对；当摘要块数达到上限（6 块）、估算总量超过预算，或发生上下文超限恢复时，将已有摘要块一并归并为单块。摘要请求自身超限时优先保留最近任务的用户原文并逐轮缩减输入；重发与摘要重试均有次数上限。
- **流适配边界（`llm`）**：保留历史正文与工具调用对，仅向生成推理项的同一模型回传原始推理项；带序号区间的摘要块附带 `atlas history` 区间回查提示。

### `store` 与本地数据

SQLite 表结构、索引与约束以 [internal/store/schema.go](../internal/store/schema.go) 的 `schemaSQL` 为唯一权威（当前 `user_version = 2`），核心由三张表组成：

| 表 | 职责与约束 |
| --- | --- |
| `sessions` | 会话元信息、`last_seq`、`context_from`、`session_type` 与 `owner_id`；`Append` 用 `last_seq` 乐观锁检测跨进程写冲突 |
| `messages` | 只追加的历史记录（`session_id`、`seq`、`kind`、`body`）；`body` 为合法 JSON 对象，但 `store` 不解析内容 |
| `blobs` | 按 `(session_id, hash)` 去重存储图片等二进制，随会话外键级联删除；由 `core` 入库前外置、读出时按需还原 |

- **迁移与只读模式**：全新建库直接执行 `schemaSQL`，旧库在单事务内按 `migrations` 逐版升级，两条路径得到的结构必须一致，遇到更新的版本报错。`OpenReadOnly` 以只读与 `query_only` 打开已有库，校验版本在 `[1, schemaVersion]` 内，绝不建空库或执行迁移，并提供不依赖 v2 列的 `Exists`、按 `kind` 分页的 `RangePage` 与流式扫描 `ScanRange`/`ScanKind`。
- **配置与偏好文件（`~/.atlas/`）**：

| 文件 | 读写归属 | 用途 |
| --- | --- | --- |
| `atlas.db` | `store`（`core` 读写，`atlas-cli` 只读） | 会话与历史数据库（WAL 模式） |
| `settings.json`、`auth.json` | `config`（`core` 只读，`gui` 设置页保存） | 模型服务、默认模型与思考深度、全局 `cache_ttl_seconds`、API Key 凭据 |
| `AGENTS.md` | `systemprompt` 读取，`gui` 全局指令页保存 | 对所有会话生效的全局系统提示词 |
| `gui.json` | 仅 `gui` | 界面主题、配色、字体、工作树目录、托盘与侧栏分组偏好 |
| `schedule.json` | `schedule`（由 `gui` 驱动） | 定时任务配置；损坏时改名备份而不阻止启动 |

### `cmd/atlas-cli`、`schedule` 与 `gui`

- **`cmd/atlas-cli`**：独立只读二进制（编译产物 `atlas`），按平台置于 `resources/<os>-<arch>/bin/` 随桌面应用打包签名。通过 `store.OpenReadOnly` 提供 `history list/search/show/tool`，输出受 10 KiB 上限保护并支持超长单行 `--byte-offset` 续读。
- **`schedule`**：只负责任务规则存取与触发点计算（本机时区、5 分钟容忍窗口、不重复触发）；由桌面进程定时轮询驱动，到点创建 `scheduled` 会话并发出内容。
- **`gui`**：仅在主线程读写界面状态，后台请求结果经 `Window.Update` 回到主线程并在界面切换后丢弃过期结果。除经 `protocol` 驱动会话外，本地实现检查器（只读 Git 更改对比、文件编辑器/预览、工作目录终端）、Git 分支与工作树隔离（分支切换与同工作树运行互斥）、后台空闲会话回收（LRU 释放监视器与核心订阅）、独立设置窗口（含 CLI 手动安装/卸载）与内置更新；详细交互与视觉标准见 [gui.md](gui.md)。

## 需要自动测试保证的行为

只测并发、持久化格式与容易静默退化的核心契约，不为小功能写单元测试：

- **持久化与迁移**：消息（含 `mask` 与带 `Prior`/序号区间的增量压缩）JSON 无损往返与旧记录兼容；`store` 的建库/迁移结构一致性、v1/v2 只读打开与分页扫描、追加冲突、`context_from` 与 blob 去重；压缩与遮蔽后重开会话的上下文一致性。
- **上下文折叠与压缩**：`Fold` 规则、冷缓存与软水位批处理遮蔽门槛、重复 `ToolCallID` 与图片结果保护、同轮将预压缩时跳过 `mask`、多块增量追加与达限归并、普通回复与摘要请求的超限重试上限及新用户消息/附件保留。
- **独立 CLI 与工具**：`atlas history` 的 `list`/`search`/`show`/`tool` 在真实与 v1 数据库上的只读查询、续页参数、10 KiB 截断与 `--byte-offset` 拼接；`shell` 超时日志清理与 `PATH` 前置去重；CLI 软链安装/卸载的归属安全校验。
- **单轮并发与队列**：写冲突使会话失效；一轮与连接解耦、`CancelTurn`、多订阅者分发、未订阅返回 `ErrNotFound`、忙碌立即发送返回 `ErrBusy`；待发队列按投递方式与版本串行处理及失败暂停；连续只读工具并发执行；单轮 `MaxRequests` 上限通知。
- **渲染一致性与界面并发**：同一段对话由实时更新与 `ListHistory` 回放建出一致显示项；同工作树的分支切换与运行互斥、独立工作树互不阻塞；工作树移除与恢复记录校验；文件重读/未保存冲突；后台空闲会话串行回收与重开；`settings.json`/`auth.json` 并发冲突保存与回滚。
- **定时任务**：`Latest`/`Next` 在跨日/跨周/跨月/夏令时与容忍窗口内的触发判定，以及 `schedule.json` 往返与损坏改名。

## 已知边界与预留扩展

- **会话列表与跨进程同步**：新建、删除会话不推送跨连接通知；多进程间无实时通道，仅在写入时通过序号发现冲突；多个 App 进程并发运行可能重复触发定时任务。
- **运行与资源限制**：单轮仅限制模型请求次数（200 次），没有时长或费用上限；任何订阅者均可取消当前轮；`ListHistory` 仍内联返回历史图片数据；高频定时任务产生的历史会话目前仅随删除任务清理。
- **远程协议扩展（`acp`、`ws`）**：适配包负责向外部协议映射，不反过来污染 `protocol`。由于 Atlas 无权限审核，开放远程入口前必须补齐认证机制、默认仅监听回环地址并明确传输加密方案。
