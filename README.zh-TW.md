# RaspAgent

[English](README.md)

透過 Raspberry Pi 上的私人網站，用手機喚醒、監控及關閉 Windows 電腦，也能傳送檔案、與本機模型聊天，以及執行自行設定的 AI 助手。所有裝置都必須使用 Tailscale；網站不對外公開，也不提供區域網路直接存取。

**實機驗證狀態：**安裝程式的完整流程、實體 Pi 上的版本更新與回復，以及 Android 瀏覽器，均尚未完成實機驗證。

Windows 保留原有 `RaspberryAgent` 服務、排程、管線與目錄識別碼、防火牆規則名稱及安裝程式識別碼，讓升級沿用既有安裝與配對設定；產品顯示名稱為 RaspAgent。

## 需求

- Raspberry Pi 5，使用 64 位元 Debian 系統執行 Hub。映像檔建置使用 Raspberry Pi OS Bookworm arm64。
- Windows x64 電腦，以及具備瀏覽器的手機。
- 每台裝置都安裝並登入 Tailscale，加入同一個 tailnet（Tailscale 私人網路）。
- Pi 與電腦位於同一個區域網路。電腦必須使用有線乙太網路，且 BIOS/UEFI 支援 Wake-on-LAN；不支援透過 Wi-Fi 喚醒。
- Pi 安裝程式／映像檔與 Windows 安裝程式已附帶 Claude Code ACP 轉接器所需的專用 Node.js LTS／`npx`，不必手動安裝 Node.js。Claude Code CLI 若未安裝，首次使用時會自動安裝；使用自有服務時仍須登入。
- 其他想使用的模型伺服器與 AI 助手須另行安裝。電源控制、監控與檔案傳輸不需要它們。

## 硬體配置與接線

以下是作者實際使用、已在實機上跑通的配置。其他硬體只要符合上方需求也可以用；擷取卡與鍵鼠模組則只支援下表列出的 USB ID。

| 角色 | 硬體 |
| --- | --- |
| Hub | Raspberry Pi 5（4GB）＋官方 27W USB-C 電源，透過 Wi-Fi 上網 |
| 電腦 | ASUS TUF GAMING B850-PLUS WIFI ＋ NVIDIA RTX 5080，有線網路 |
| 螢幕 | ASUS PG27UCDM |
| HDMI 擷取卡 | AVerMedia GC553（USB ID `07ca:0553`） |
| HDMI 分配器 | 1 進 2 出 HDMI splitter |
| 鍵鼠模組 | CH9329 ＋ CH340 雙 USB-A 線（Pi 端 USB ID `1a86:7523`；也支援 CP2102 `10c4:ea60`） |

```text
                                         ┌── HDMI ──► 螢幕（PG27UCDM）
RTX 5080 HDMI 輸出 ── HDMI ──► 分配器 1→2 ┤
                                         └── HDMI ──► GC553 擷取卡 ── USB ──► Pi 藍色 USB 3.0

PC USB 孔 ◄── CH9329 端 ══ 雙 USB-A 線 ══ CH340 端 ──► Pi 藍色 USB 3.0

PC 網路孔 ── 網路線 ──► 路由器 ◄── Wi-Fi ── Raspberry Pi 5 ◄── 官方 27W USB-C 電源
```

### 接線步驟

1. **螢幕的 DP 線要拔掉。** BIOS 與開機畫面只會輸出到一個接口；DP 若還接著，BIOS 會走 DP，擷取卡就看不到 BIOS。改成 RTX 的 HDMI 接到分配器，分配器一路接螢幕、一路接 GC553。
2. **GC553 的 USB 插 Pi 的藍色 USB 3.0 孔。** Pi 安裝程式會設定 `usbcore.quirks=07ca:0553:c`（沒有它擷取卡會串流一次就卡住），設定後請重插擷取卡或重開機。HDMI 沒訊號時，擷取卡會輸出固定的「No Signal」畫面。
3. **CH9329 雙 USB-A 線：CH340（序列埠）那端插 Pi，CH9329（鍵鼠）那端插 PC。** 插反不會動。PC 端建議插主機板後方 I/O 的 USB 孔。模組需維持出廠預設的協定模式與 9600 baud。PC 完全斷電時 CH9329 端沒電，網站狀態會顯示 `no_response`，屬正常現象。
4. **電源用官方 27W。** Pi 5 只有在 5V/5A 電源下才會開放完整 USB 電流，兩個 USB 裝置同時使用時不要用一般手機充電器。
5. **網路：PC 一定要有線，Pi 可以用 Wi-Fi。** 喚醒封包由 Pi 從預設路由的網卡廣播（安裝程式自動偵測並寫入 `/etc/raspagent/hub.yaml` 的 `lan_interface`，Wi-Fi 時為 `wlan0`），經路由器送到有線的 PC。之後若改用有線或換網卡，修改 `lan_interface` 並執行 `sudo systemctl restart raspagent-hub`。若喚醒失敗，確認路由器沒有開啟 AP 隔離（無線／有線隔離）。

### BIOS 與 Windows 設定

- BIOS：開啟網卡喚醒（ASUS：`Advanced → APM Configuration → Power On By PCI-E`）並關閉 `ErP Ready`，否則關機後網卡不供電，無法喚醒。
- Windows：Windows 安裝程式可代為啟用網卡的 Wake on Magic Packet 並關閉快速啟動（需你同意）。

### 確認接線

在 Pi 上執行 `lsusb`，應看到 `07ca:0553`（GC553）與 `1a86:7523`（CH340）。接著到網站「設定 → 畫面擷取」與「設定 → 鍵盤與滑鼠」選擇這台電腦、啟用並按「重新檢查」。狀態說明見[疑難排解](docs/troubleshooting.md#hdmi-capture-states)。

## 安裝 Pi Hub

以下版本檔名均來自[發行工作流程](.github/workflows/release.yml)。工作流程只建立草稿；維護者發布版本後，使用者才能下載。請從 [Releases](https://github.com/ShiQu1218/RaspAgent/releases) 下載，並在執行前核對 `SHA256SUMS`。

### 新的 Pi

1. 下載 `raspagent-hub.img.xz`，以 Raspberry Pi Imager 寫入記憶卡。
2. 在記憶卡的開機分割區建立純文字檔 `raspagent-authkey`，內容為你的 Tailscale 驗證金鑰。Linux 將此分割區掛載於 `/boot/firmware`。
3. 啟動 Pi。`packaging/pi/firstboot.sh` 會先刪除金鑰檔，再嘗試加入 Tailscale，然後透過 Tailscale Serve 提供 Hub。若加入失敗，須重新放入金鑰檔。映像檔建置預設停用 SSH。

腳本不會讀取 Imager 自訂欄位中的 Tailscale 驗證金鑰；請使用上述檔案。

### 已有系統的 Pi

在 Pi 的終端機操作。從發行版本下載並檢查 `install.sh`，先安裝並登入 Tailscale，再執行：

```sh
sudo tailscale up
sudo bash install.sh
```

實際腳本為 [packaging/pi/install.sh](packaging/pi/install.sh)。若缺少 Tailscale，腳本可以安裝，但完成設定前仍須登入。遇到這種情況，執行 `sudo tailscale up`，再執行：

```sh
sudo bash /usr/local/lib/raspagent/install.sh --finish
```

安裝程式下載 Hub 與服務檔、核對下載資產的版本校驗碼、建立服務帳號，並使用 `tailscale serve --bg` 對外提供 `/run/raspagent/hub.sock`。設定檔位於 `/etc/raspagent/hub.yaml`。

## 首次使用與 Windows 安裝

從已連上 Tailscale 的裝置，開啟 Pi 安裝程式顯示的 HTTPS 網址，例如 `https://<your-pi>.tailnet.ts.net`。

首次使用共有四步：建立擁有者、連接電腦（安裝程式、Raspberry Pi 位址與配對碼）、測試開機，再選擇是否新增 AI 助手。配對成功會自動前進。開機檢查清單只在測試失敗或主動展開時顯示。中途可先離開，再從同一瀏覽器的選單繼續。資料夾、本機模型與外部 AI 存取移至設定。

Windows 安裝程式由 [packaging/windows/setup.iss](packaging/windows/setup.iss) 建置：

1. 在電腦安裝並登入 Tailscale。
2. 從發行版本下載並執行 `RaspAgentSetup.exe`，需要系統管理員權限。
3. 未簽署的安裝程式可能觸發 Windows SmartScreen，顯示「Windows 已保護您的電腦」。確認下載來源與校驗碼，且信任此檔案後，可選擇「其他資訊 → 仍要執行」。不要全面停用 SmartScreen。
4. 輸入不含連接埠的 Hub HTTPS 網址與有效配對碼。精靈的配對步驟會顯示這兩項。
5. 選擇是否讓 Tailscale 在 Windows 登入畫面持續執行，以及是否啟用網卡喚醒並關閉快速啟動。兩項變更都需要你的同意。BIOS 設定仍須手動調整。
6. 登出再登入，啟動安裝程式登記的工作階段輔助程式。本機模型、電腦上的AI 助手、指令與剪貼簿操作都需要已登入的使用者。
7. 登入後工作列通知區會出現 RaspAgent 圖示，可從選單「Turn off／Turn on」暫停或恢復 Agent（服務仍保留連接埠，暫停期間 Hub 會看到 Agent 離線）。

配對碼有效期限為 10 分鐘，只能使用一次；失敗五次後失效。安裝程式允許輸入新碼重試。請參閱[疑難排解](docs/troubleshooting.md)。

## 從網站新增本機模型與AI 助手

**本機模型**透過 OpenAI 相容 API 提供模型。**AI 助手**透過標準輸入／輸出的 ACP 協定執行工作。範本會預填可編輯欄位，指令在選定的電腦或 Pi 執行；儲存範本不會安裝軟體。Claude Code 會在按下「登入」、「測試」或送出任務時檢查 CLI，缺少才自動安裝。僅選取助手或瀏覽模型選項不會安裝。

### 本機模型

在「設定 → 本機模型」新增本機模型，並選擇執行主機。

- **LM Studio：**先安裝 LM Studio，讓已登入的電腦使用者能執行 `lms`，再選擇範本。範本使用 `lms server start`、`lms server stop`、健康檢查網址 `http://127.0.0.1:1234/v1/models`、API 基底網址 `http://127.0.0.1:1234/v1`，以及 `lms load {model} --context-length {context} -y`，上下文長度為 `64000`。檢查、儲存並啟動。
- **自訂伺服器：**填入名稱、主機、實際啟動指令、選填的停止指令、健康檢查網址與 OpenAI 相容 API 基底網址。網址必須使用 `127.0.0.1` 等明確的回送位址，不能使用 `localhost` 或區域網路位址。必要時在進階設定填入絕對工作目錄與模型列出／載入指令。載入指令可使用 `{model}` 與 `{context}`。伺服器應僅監聽回送位址。

### AI 助手

在「設定 → AI 助手」新增AI 助手，檢查指令與主機，按下「測試」後儲存。測試會執行草稿中的指令，請只使用可信任的指令。

- **Claude Code：**在「設定 → AI 助手」新增或編輯助手，將「執行位置」選為 **Raspberry Pi** 或**電腦**，測試後儲存。範本會保留你手動選擇的位置。若想在新任務中選擇兩端，可各建立一個助手。範本執行 `npx --yes @agentclientprotocol/claude-agent-acp@0.100.0`，所選主機的執行帳號必須能使用 Node.js；使用 Claude 自有服務時，安裝後仍須在該帳號下登入 Claude Code（Pi 為 `raspagent-exec`）。選擇 **Claude Code + local model**，會在進階設定預填 `ANTHROPIC_BASE_URL={apiRoot}`、`ANTHROPIC_AUTH_TOKEN=local` 與 `ANTHROPIC_MODEL={model}`。

  手機登入：選定執行位置後，按「登入 Claude Code」→「開啟官方登入頁」，在官方網站完成授權，再將完整驗證碼（包含 `#` 後的文字）貼回「登入驗證碼」，按「完成登入」。看到登入成功後再測試、儲存助手。若缺少 Claude Code，會使用[官方原生安裝程式](https://code.claude.com/docs/en/setup)的 stable 通道，安裝到執行帳號，不使用系統管理員／root 安裝。已安裝的版本會保留；登入畫面會顯示安裝進度，支援取消與重試。安裝程式已附帶 ACP 轉接器所需的 Node.js／npx。電腦端也須有已登入的 Windows 使用者工作階段，並更新 Agent 以支援此功能。

  登入流程五分鐘後逾時，切換主機或離開設定頁會取消尚未完成的登入。取消流程不會登出已完成的登入。憑證由執行端 Claude Code 儲存，不會存入手機瀏覽器或 Hub；相同執行帳號的 Claude 助手共用登入。這個功能使用執行帳號的預設／繼承設定目錄，若自訂啟動指令另外指定設定目錄，須在相同目錄另行登入。助手權限仍由使用者透過原有設定與核准流程決定。

- **Hermes：**為選用元件，基本安裝不會安裝它。在 Pi 下載並檢查發行版本的 `install-hermes.sh`，將預留文字換成可信任的確切標籤或提交：

  ```sh
  sudo env HERMES_REF='<exact-tag-or-commit>' bash install-hermes.sh --yes
  ```

  [腳本](packaging/pi/install-hermes.sh)會以 root 擁有的安裝取代 `/opt/hermes`，不會排程自動更新；請保持 Hermes 自動更新關閉。腳本未設定上游自動更新選項，因此無法從本專案確認該設定。規格記錄曾使用 Hermes `0.22.6` 進行驗證，但本專案未確認其上游標籤的實際拼法。選擇 Hermes AI 助手範本（`hermes acp`，主機為 Pi），測試並儲存。本機模型的環境變數可自行編輯。

Pi 上的AI 助手與指令以無特權的 `raspagent-exec` 帳號執行，與 Hub 的 `raspagent` 帳號分離。電腦上的AI 助手使用已登入使用者的權限。AI 助手自行決定何時詢問；手機提示不是安全邊界。啟用前請閱讀[安全說明](docs/security.md)。

在「新工作」的輸入區選擇 AI 助手或本機模型，送出時可自動喚醒電腦並啟動模型。選擇本機模型時會啟動本機模型並執行設定的載入指令。同時只執行一個本機模型。

## 功能與限制

- 喚醒、關閉及重新啟動已配對的電腦，顯示是否有使用者登入。
- 電腦與 Pi 的即時指標；有 `nvidia-smi` 時提供 NVIDIA GPU 指標。不儲存指標歷史。
- 可編輯的本機模型與 ACP AI 助手、模型選擇、串流聊天及AI 助手權限提示。不提供推播通知。
- 共用資料夾的檔案上傳／下載、資料夾 zip 傳輸、新增資料夾、相機上傳與聊天附件。不支援續傳。
- 由使用者按鈕觸發的文字剪貼簿交換，需要電腦已有使用者登入。
- 各 AI 用戶端專屬的 MCP 權杖、權限、網站核准及保留 30 天的稽核紀錄。MCP 端點為 `https://<your-pi>.tailnet.ts.net/mcp`。在設定中建立 AI 用戶端，即可取得權杖與可複製的 Claude Code 連線指令。
- 英文與繁體中文介面。僅支援一台電腦與一位擁有者；不提供畫面檢視、遠端登入或強制斷電。

[疑難排解](docs/troubleshooting.md) · [安全與漏洞回報](docs/security.md) · [GPL-3.0 授權](LICENSE)

## 網站導覽

側邊選單包含「新工作」、「傳送檔案」、「電腦」、「待核准」（有待處理項目時）、「進行中」、「最近」與「設定」。每項工作都有 `#/work/:id` 連結。結束工作後保留唯讀對話；閒置的模型工作會列在「最近」。

「設定」（`#/settings`）包含 AI 助手、本機模型、資料夾與上傳、語言、電腦與配對、更新及工作紀錄。外部 AI 存取、活動紀錄與備份還原標示為「進階」。表單的指令、網址與環境變數預設收在「進階」。備份還原可匯出與匯入設定，機密值需重新輸入。套用更新與回復上一版都需要確認。

工作紀錄儲存在 Raspberry Pi，預設保留 90 天。可在「設定 → 工作紀錄」改為 30、90、365 天或永久保留。「刪除所有已結束的工作」需確認，且保留進行中的工作。對話以明文存於資料庫，詳見[安全說明](docs/security.md)。

## 多台電腦

一台樹莓派可配對多台 Windows 電腦。在「設定 → 電腦」產生新的配對碼，於另一台電腦執行安裝程式即可新增，不會覆蓋既有配對。同一張網卡再次配對會更新該電腦的連線與權杖。

使用選單中的「選擇電腦」切換目標；每個分頁可選不同電腦。切換會回到新工作頁面，既有助理工作階段仍綁定原電腦。共用資料夾、上傳目的地與工作紀錄依電腦分開，助理與引擎範本設定則共用。切換電腦會重新載入頁面，因此進行中的模型回覆串流會中止；請先完成檔案傳輸。

REST 與 SSE 可加上 `?computer=<id>`；`GET /api/v1/computers` 列出配對電腦。MCP 用戶端可使用 `/mcp?computer=<id>`。未指定時保留第一台電腦（ID 1）的相容行為。舊配對與 `agent-token.json` 保留，新增電腦使用獨立的 `agent-token-<id>.json`。升級資料庫至版本 11 後，舊版 Hub 無法直接開啟，降版前須還原備份。

### HDMI 畫面擷取

在「設定 → 畫面擷取」可啟用 HDMI 擷取（預設關閉），即使電腦 Agent 未連線也能檢視電腦畫面並開放給已授權的 AI MCP 用戶端。開啟後會暴露螢幕上所有內容；安裝程式設定 ffmpeg 與 USB quirk 後請重插 GC553 或重開機。詳見[疑難排解](docs/troubleshooting.md#hdmi-capture-states)與[安全說明](docs/security.md#hdmi-screen-capture)。Pi 端啟用 RaspAgent 工具的 ACP 助手（Pi 上 Claude Code 預設開啟）會取得暫時性 MCP 工作階段憑證（套用預設政策，`control` 免核准、`high-risk` 需核准）；電腦端助手不會自動取得。

### CH9329 USB 鍵盤與滑鼠控制

在「設定 → 鍵盤與滑鼠」（`#/settings/hid`）可啟用 CH9329 USB-HID 控制（預設關閉，並提供獨立的外部 AI MCP 開關）。透過連接於 Raspberry Pi 與 PC 之間的 CH9329 模組，即使 Windows 或電腦 Agent 未連線（例如登入畫面或 BIOS），也能在控制模式中點擊畫面、發送快捷鍵或輸入文字（輸入內容絕不寫入稽核紀錄）。詳見[疑難排解](docs/troubleshooting.md#ch9329-usb-hid-states)與[安全說明](docs/security.md#ch9329-usb-hid-keyboard-and-mouse-control)。
