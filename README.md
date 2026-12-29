# PadBrowser · iPad mini 2 / iOS 12

个人侧载用的浏览器原型，目标为 iPad、arm64、最低 iOS 12.0。Windows 不需要安装 Xcode：在 GitHub Actions 的 macOS 机器上构建，再由 Windows 的 Sideloadly 签名安装。**这是源码，不是已签名的 IPA。**

## 1. 在 Windows 生成 IPA

1. 在 GitHub 新建一个空的**私有**仓库（不要自动添加 README / License）。不要上传节点、订阅、服务器配置、Apple ID 或证书。
2. 在项目根目录运行下面的命令（Git Bash，替换仓库 URL）。已有仓库只需提交并推送相应文件。不要漏掉隐藏的 `.github` 文件夹。

   ```bash
   git init -b main
   git add .github .gitattributes .gitignore engine ios scripts README.md
   git commit -m 'Build PadBrowser for iPad'
   git remote add origin https://github.com/你的用户名/PadBrowser.git
   git push -u origin main
   ```

3. 在 GitHub 仓库的 **Actions → PadBrowser IPA** 查看运行。推送到 `main` / `master` 自动触发，也可用 **Run workflow**。私有仓库的 macOS runner 消耗 Actions 额度，先检查账户可用额度和费用限制。
4. 构建成功后在该次运行底部下载 **Artifacts → PadBrowser-iOS12-arm64**，先解压下载的 ZIP，得到 `PadBrowser.ipa`。不要再次解压 IPA。产物保留 7 天。构建不需上传任何 Apple 或节点凭据。
5. 如构建失败，先查看 `check`（Linux 测试）或 `build`（macOS 构建）中最先失败的步骤。工作流优先使用 Xcode 16.4，Go 固定 1.23.12。若有 Mac，可在安装完整 Xcode 后以同一 Go 版本运行 `bash scripts/build.sh`，产物为 `build/PadBrowser.ipa`。

## 2. Sideloadly 安装

- 仅从 [Sideloadly 官网](https://sideloadly.io/) 下载。按官网 Windows 指南准备 iTunes、iCloud 和 Apple 驱动。USB 连接并解锁 iPad，点“信任此电脑”。
- 选择设备，拖入 `PadBrowser.ipa`，输入普通 Apple ID，使用默认 Apple ID 签名，点击 **Start**，按要求验证。无需付费开发者会员，但**必须有可用于免费签名的 Apple ID**。签名依赖苹果服务和当时的免费账户政策。
- 安装后在 iPad 的“设置 → 通用 → 描述文件与设备管理 / 设备管理”里信任自己的开发者证书。iOS 12 不需要开启新版 iOS 的“开发者模式”。
- 免费签名一般 7 天到期。保持相同 Apple ID 和最终 Bundle ID，优先覆盖续签，避免卸载导致本地数据丢失。保留可信的节点备份。不要安装来源不明的根证书。

## 3. 复用 OCI 上已有的 sing-box

**已有可用的 VLESS + Reality + TCP 节点时，只需导入客户端分享链接，不需要改服务端、改 iPad Wi-Fi、加 HTTP/SOCKS 入站或开新端口。** 其他应用不通过 PadBrowser。若导入的是其他供应商的链接，出口属于那个节点，并不会自动经过你的 OCI。

在 OCI 上检查现有部署（示例针对 Linux systemd，容器部署请使用容器实际配置和日志）：

```bash
sing-box version
sudo systemctl status sing-box --no-pager
sudo systemctl cat sing-box   # 查看实际配置路径，输出不要公开
sudo ss -lntp
sudo journalctl -u sing-box -n 40 --no-pager
```

核对 `inbounds` 中对应条目：`type` 是 `vless`，`tls.enabled`、`tls.reality.enabled` 均为 `true`，传输为普通 TCP（通常无 `transport` 字段），并且现有路由允许它访问互联网。gRPC、XHTTP、WS 等传输不是这个版本的节点协议。已跑通的节点不建议为此改配置。

**可选：为 iPad 单独分配一个可撤销的 UUID。** 用 `sing-box generate uuid` 生成，备份后仅向现有 VLESS 入站的 `users` 数组**追加**一个对象，不要覆盖其他用户、密钥、路由和监听设置。举例：

```json
{"name":"pad-mini-2","uuid":"替换为新生成的UUID","flow":"xtls-rprx-vision"}
```

如果使用普通 VLESS 无 Vision，用户对象和分享链接都去掉 `flow`。如配置是由面板管理的，在面板内新增用户。示例单文件部署的检查和重启命令如下，**先确认实际路径**；多文件配置请使用服务原有的 `-C` 等参数检查整个配置集。重启会中断现有连接。

```bash
# 编辑前备份到配置目录以外，限制读取权限
sudo install -m 600 /etc/sing-box/config.json /root/sing-box-before-pad.json
sudoedit /etc/sing-box/config.json
sudo sing-box check -c /etc/sing-box/config.json && sudo systemctl restart sing-box
sudo systemctl is-active sing-box
```

若无法从设备连接：检查实例公网 IP、域名解析、OCI VCN 的 NSG 或安全列表以及主机防火墙，允许客户端来源访问**已有 Reality 的 TCP 监听端口**（不一定为 443）。不需要为浏览器放行 UDP、开放管理端口或创建公网明文代理。不要关闭防火墙。检查服务器及 iPad 自动校时。客户端只使用**公钥**；不要复制服务端 `private_key` 到 iPad，不要为了查公钥重生成正在用的密钥对。

### 分享链接格式

优先从现有已验证的客户端或面板导出分享链接。下面仅为占位符，不可直接连接：

```text
vless://UUID@SERVER:PORT?encryption=none&flow=xtls-rprx-vision&security=reality&sni=SERVER_NAME&fp=chrome&pbk=PUBLIC_KEY&sid=SHORT_ID&type=tcp&headerType=none#My%20OCI
```

- `SERVER:PORT` 为 OCI 的可达域名或公网地址和**节点**端口。IPv6 字面值加方括号。`sni` 为现有客户端能用的 Reality 服务器名，不一定等于 OCI 域名。
- `UUID` 对应 `users[].uuid`；`flow` 与对应用户一致（Vision 或空）；`pbk` 是 Reality 公钥；`sid` 是 `tls.reality.short_id` 列表中某个可用值，最多 16 位偶数长度十六进制。空 SID 仅在服务器允许时可用。
- `type=tcp` 或 `raw`，`headerType=none`，`encryption=none`。`fp` 默认 chrome，亦支持 firefox、safari、ios、edge。`#` 后为可选 URL 编码名称，可含中文、空格、emoji。这里的 `fp=chrome` 不是把网页引擎变成 Chrome。
- 参考：[sing-box VLESS 入站](https://sing-box.sagernet.org/configuration/inbound/vless/)、[TLS / Reality](https://sing-box.sagernet.org/configuration/shared/tls/)。请以服务器安装版本的文档为准。

## 4. 使用与验收

1. 在 iPad 上复制一条或多条 `vless://` 链接（每行一条），打开应用点“从剪贴板导入”，之后也可用“更多 → 节点管理 → 剪贴板导入”。仅在主动操作时读取剪贴板。**不是订阅 URL**。最多 100 条，按去掉名称且标准化查询参数顺序的链接去重；无效条目会被跳过。链接含登录凭据，不要发给他人，导入后可复制无敏感内容的文字覆盖剪贴板。
2. 第一次默认选择首个有效节点。后续导入不改变选择。节点管理里点选切换、左滑删除；切换会取消旧请求、在线播放和下载，保留现有标签，需手动刷新。删除当前节点自动选择下一条，删空则停止代理并清空标签。节点和选择顺序存放在本机钥匙串，书签、历史及下载**不会**随节点切换隔离。
3. 点“检查出口 IP”（访问 `https://api.ipify.org/`），与 OCI 上 `curl -4 https://api.ipify.org/` 或已有客户端的出口对照。IPv6、NAT、链式代理或分流可能改变出口。用 Safari 对比，确认系统代理未改变。如浏览器显示本地出口，先停止使用，核查请求接管。可再用一条测试用的不可达节点打开未缓存网页，确认应报错而非直连。
4. 地址栏输入网址或搜索词（默认 Google）；“标签”可新建、切换、左滑关闭，最多 5 个，不持久化。更多菜单支持书签、最近 250 个不同网址历史、删除/清空历史、清除 Cookie 与网络缓存、页内文本查找（最多 1500 处，不跨 DOM 文本节点）。**没有无痕模式。**
5. “更多 → 页面链接与视频”列出页面前 500 个链接/视频元素的 HTTP(S) 地址，可在新标签打开或下载。“下载管理 → 新建”可粘贴直链，单任务、前台运行、最多 512 MiB，支持进度、取消、删除、分享至文件，不支持断点续传；重定向后不转发 Cookie。MP4/M4V/MOV 也可先完整下载到本地再用系统播放器打开，须是系统支持的格式，如 H.264 + AAC。

## 5. YouTube 内嵌播放与广告拦截

**YouTube 固定使用网页内嵌系统播放器。** 点击封面或标题后打开观看页，系统播放器固定在网页上方，下方仍可滚动查看评论和推荐。也可从地址栏、工具栏「播放」或页面链接列表打开视频。支持 `watch?v=…`、`youtu.be/…`、`shorts/…`、`live/…`、`embed/…`，播放时以视频 ID 为准。

- **选择画质：** 在 YouTube 内嵌播放器上方点「画质 · 自动」，可查看当前画面尺寸，选择视频提供的分辨率或切回「自动」。自动模式优先尝试 HLS 和最高档带声音的 MP4。若探测失败，还会尝试同一份播放信息中的 360p 带声音 MP4（如有）。仅多档 HLS 会随网络动态调整。菜单按本次播放信息列出可识别的档位，不提前下载各档视频；若新档位在就绪前加载失败，会尝试恢复原画质。切换点播时尽量保留进度和暂停状态，直播按新流的默认位置播放。每个新视频默认使用「自动」。
- **网页双轨 · iPad 本机播放（实验性）：** 旧版 WebKit 缺少 MediaSource 时，只有手动选档才会启用内置的 H.264/AAC 分片接收器，首次播放和打开画质菜单不改变网页的媒体能力。在「画质」选 720p 或 1080p，若网页播放器支持对应档位，优先让它按自己的正常流程取流。若网页未能交付可用的双轨分片，会尝试已找到的同档系统播放器来源（如有）。接收器通过同源的本机拦截通道交付未加密 fMP4，Go 在内存中组帧、核对视频实际尺寸和双轨时间，再经本机 HLS 交给 AVPlayer。不需要电脑、远程调试、转码或配套服务器。网页缓冲按进度回收，Go 双轨缓冲限制 24 MiB，系统进度条可能只显示最近的缓冲窗口，不能任意跳到未缓存的位置；要大幅跳转可切回 360p，拖动后再选高清。旧系统网页脚本兼容性、实际下发格式和设备性能可能影响播放，建议先试 720p。
- **分片可用性：** HLS 菜单来自清单，列出分辨率不代表分片一定能播放。若走远端 HLS，手动选档时先在后台按当前进度检查目标分片的开头；若视频服务器拒绝（例如 HTTP 403）、数据为空或格式异常，保留当前画质并在菜单中显示原因。切换后等待首帧，18 秒仍未显示时尝试恢复原画质。检查成功也不能保证之后的每个分片都可用。
- **只有 360p 时：** 播放器就绪后重新读取当前视频的网页数据和最新会话，在后台补查（最多 12 秒）。有网页会话时优先使用同一视频的观看页，必要时用桌面 Safari 标识请求同一视频的桌面版观看页，查找系统播放器支持的多档 HLS 清单。清单及其分片沿用该标识。使用网页会话时，**不再调用匿名 iOS 接口**。页面明确显示已登录但系统未提供观看页 Cookie 时会提示刷新。只有没有网页 Cookie 且未检测到登录状态时，才可能补查公开播放接口。验证、限流或拒绝播放时不换身份重试。补查不会打断原流，找到高清后点「画质」选择。若网页未提供高清直链、音轨或索引等必要信息，菜单会说明原因；其他设备有高清不代表此播放器能使用相同的流。
- 工具栏「取消 / 停止」可结束当前播放。离开观看页、切换标签、清除 Cookie 或切换节点会结束页内播放，回到原页面可刷新重试。直链播放方式不变。
- **媒体由当前节点转发。** 应用读取与视频 ID 匹配的播放信息，仅向系统播放器提供本次播放的随机本机地址。网页双轨模式仅使用当前网页播放器获取的未加密数据，不放开原生媒体网络直连。播放时隐藏网页原有的视频区域，停止后恢复。
- 如果旧 WebKit 无法显示 YouTube 页面或识别某张卡片，可用工具栏「播放」输入视频链接，或从「更多 → 页面链接与视频」点选。也支持公开的 MP4/M4V/MOV 直链及常规、未加密的 M3U8 (HLS)。支持按需读取和拖动进度（取决于源站 Range、索引及格式）。在线播放不保存完整文件，不需额外部署服务。媒体请求不附带网页 Cookie。
- **“登录以确认你不是机器人”不是付费会员提示。** 点「前往 YouTube 登录」或「更多 → YouTube 登录」，在 PadBrowser 内的官方页面完成验证，保持原节点不变，返回 YouTube 后点工具栏「重试」重新播放刚才的视频。可在「更多」取消待重试的视频；切换节点或清除 Cookie 也会清除待重试记录。普通限流请稍后再试。系统 Cookie 有效时可复用会话，不能保证永久免登录。Google 可能拒绝旧系统或内嵌浏览器登录；Safari 的登录状态不会同步到本应用。
- 播放器只为 `https://www.youtube.com/watch` 和 `https://m.youtube.com/watch` 分别读取系统中匹配该网址的 Cookie。仅允许这两个观看页之间或站内同一视频的 HTTPS 跳转（最多 3 次），每次按目标主机选用对应 Cookie，不转发上一跳的 Cookie 请求头。不会把网页 Cookie 复制到 API、CDN、视频分片、直链或本机播放地址，不额外保存密码或会话。登录不赋予付费、地区或年龄受限资源的访问权限。不要提供密码、验证码或 Cookie 给他人。
- **网页广告拦截默认开启。**「更多 → 网页广告拦截」可查看本次启动拦截的网络请求数、全局开关或暂停/恢复当前主机的拦截。设置保存在本机，修改后手动刷新已打开的标签。网站例外依据 WebKit 提供的主文档主机；缺失时取请求主机。内置精简广告域名和路径规则、本地隐藏样式及 YouTube 播放器广告字段过滤，不下载外部订阅。严格 CSP、站点变更等可能影响效果。关闭网页拦截不会关闭点开即播。
- **正片选择与限制：** 优先使用网页当前的播放数据，必要时用同一会话请求观看页。查找与视频 ID 匹配的 HLS、H.264 + AAC 合流 MP4，也支持具有直接可读地址、HTTP Range 及有效 `sidx` 索引的 H.264 和 AAC-LC 分轨 fMP4 点播，在本机生成 HLS 播放列表，按需读取原始字节，不转码。支持略过已结束 HLS 点播中由 `EXT-X-CUE-OUT` / `EXT-X-CUE-IN` 成对标注的广告段。不能识别所有服务端拼接广告、视频内口播或植入。YouTube 接口、客户端版本及 CDN 访问要求可能变化；受地区、登录、年龄、付费、DRM、签名、令牌、节点或设备解码能力限制时可能没有可播放的流。不保证每个视频都能播放或所有广告都能消除。
- **实机验收建议：** 打开 `https://m.youtube.com/`，点搜索结果的缩略图、标题及下滑新加载的卡片，确认系统播放器出现在网页上方，下方可以浏览评论；检查声音、拖动、旋转、返回、切换标签和停止播放。再测试频道链接、Shorts、播放取消、不可用节点和网站例外。网页打开失败与正片流不可用是不同问题，可单独用直链测试。

## 6. 已知边界

- iOS 12 的 WKWebView 没有 iOS 17 才引入的 [proxyConfigurations](https://developer.apple.com/documentation/webkit/wkwebsitedatastore/proxyconfigurations-cdc1)。本项目使用已弃用的 UIWebView + NSURLProtocol，Go 内的 Xray 仅配置一个 VLESS 出口，没有通用本地代理入站，也不需要 Network Extension 权限。在线播放期间会临时监听 `127.0.0.1` 的随机端口，使用每次播放独立的随机路径，仅供系统播放器读取已登记的媒体；HLS 清单内的资源也改写为本机路径，经现有节点请求。退出播放、切换节点或取消即停止。仅供个人测试，不适合 App Store。
- 接管到的 HTTP(S) 请求失败不回退直连，网站 TLS 证书仍校验，单个网页资源和上传限制 10 MiB。**不是系统 VPN、无法保证 WebKit 的每种网络行为都被接管**。节点域名本身可能经本地 DNS 解析；网站、系统服务、预取等流量须实机验证。旧系统、旧根证书、旧 WebKit 和固定版本网络库存在兼容及安全限制，不建议用于支付、网银或敏感账号。
- 通过附加 CSP 限制原生媒体、对象和原生 WebSocket；普通 HTML 注入一个同源适配脚本，使用 XHR 传送 WebSocket 帧，已支持基本文本和二进制消息（同主机、端口和对应协议，最多 6 路，单帧 1 MiB）。严格 CSP、跨域、实时性要求高的站点可能不工作。**不开放网页原生媒体直连，不支持 DRM、WebRTC、通用 MSE / blob 视频或加密 HLS。仅为 YouTube 观看页提供上述有限的明文双轨接口，不自行实现 SABR**。直播会回收旧分片地址，但超长或层级过多的清单仍可能达到保护上限。不是 Chromium，不保证所有现代网页加载。
- 本地测试：在 `engine` 下用 Go 1.23.12 执行 `go test -mod=readonly ./...`。测试使用临时本机 Xray 服务端、TLS 测试站点、模拟节点与模拟 YouTube 响应，不访问私人节点。项目根目录运行 `node scripts/youtube_test.js` 可检查点击路由。安装 FFmpeg（含 libx264）和 FFprobe 后，在 `engine` 目录用 Git Bash 执行 `PADBROWSER_MEDIA_TEST=1 go test -mod=readonly -run TestStreamDecode -v` 可用生成的静音样片验证 MP4、HLS 实际解码及跳过广告段。以上不替代 Apple SDK 编译、Sideloadly 签名、真实 iOS 12 请求接管、YouTube 播放与 OCI 连通性验证。


## 7. 低内存模式与验证

- 逻辑标签最多 5 个。优先驻留当前页与最近使用的一个后台页，其他可重载 GET 页可显示为「休眠」。收到系统内存警告时也会尝试释放最近的后台页、静态缓存和空闲连接。非 GET、检测到编辑的页面等会跳过；这不是硬性两页限制。恢复休眠页会重新 GET 并尝试恢复滚动位置，**不保留原 DOM、页面内前进后退栈或全部脚本状态**，重要草稿请先保存。切换节点后恢复使用当前节点。
- 「更多 → 性能统计」显示启动以来的网页响应数、HTTP/2 响应数、桥接数据量、缓存命中、驻留页数和 Go 堆大小；不记录 URL 或凭据。这不是进程总内存。Go 软内存目标为 64 MiB，不含 UIWebView、图片、播放器与原生内存。
- 普通网页资源按最多 64 KiB 一块传给 WebKit，每个请求最多排队 3 块；普通 HTML 先看约 2 KiB 以保留 BOM 和 doctype。需要完整过滤的 YouTube 文档串行处理。网页 10 MiB 限制与 40 秒请求超时仍有效，不保证无限期 SSE。HTTP/2 由 HTTPS 协商，WebSocket 升级使用独立 HTTP/1.1 连接，消息改为批量长轮询。
- 静态资源使用独立 NSURLCache（内存 8 MiB、磁盘 64 MiB、单项 1 MiB、最长一小时），限无查询参数且无 Cookie、认证、Range 等的 HTTPS GET，须显式 `public, max-age` 且无 Set-Cookie 或 Vary。首次使用、切换节点、调整广告设置、清除 Cookie 等会清除缓存。清除 Cookie 会取消进行中的网页请求和 WebSocket，不删除书签、历史、下载或网页本地存储。
- YouTube 会先解析首份 HLS 清单，短时复用探测结果。首份不支持时探测同一响应内的合流 MP4；若已选 HLS 在 AVPlayer 就绪前失败，最多切换一次同一响应内的备用 MP4。后续分片、解码、网站接口和登录限制仍可能导致失败。清单请求超时 18 秒，媒体正文单次阻塞读取超时 20 秒。只对未开始转发、无 Retry-After 的 502/503/504 重试一次；直播跟踪当前和前两次清单的资源。

本地回归（Git Bash，Go 1.23.12、Node 22、FFmpeg/FFprobe）：

```bash
node scripts/youtube_test.js && node scripts/browser_test.js
cd engine
go vet -mod=readonly ./...
PADBROWSER_MEDIA_TEST=1 go test -mod=readonly -count=1 ./...
go test -mod=readonly -run '^$' -bench BenchmarkWebStream -benchmem -benchtime=5x ./...
```

基准测量模拟普通图片及 HTML 的 Go 读取、注入、分块回调，使用计数接收端，不含网络、C/Objective-C 复制和渲染。Linux CI 另跑定向 `-race`。真机请对比冷/热加载，连续切换 5 个标签，检查表单、休眠恢复、播放取消与拖动、节点切换及清除 Cookie 后的状态；用 Instruments 的 Allocations、Time Profiler、Energy Log 测量实际内存和卡顿。iOS 12 兼容性优先，暂不直接替换 Go 或 Xray 版本；升级需要重新验证最低系统版本、隧道、取消与媒体兼容性。
