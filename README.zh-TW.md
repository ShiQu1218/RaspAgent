# RaspAgent

[English](README.md)

透過 Raspberry Pi 上的私人網站，用手機喚醒、監控及關閉 Windows 電腦，也能傳送檔案、與本機模型聊天，以及執行自行設定的 AI AI 助手。所有裝置都必須使用 Tailscale；網站不對外公開，也不提供區域網路直接存取。

**實機驗證狀態：**安裝程式的完整流程、實體 Pi 上的版本更新與回復，以及 Android 瀏覽器，均尚未完成實機驗證。

Windows 保留原有 `Raspberry Agent` 安裝程式識別碼與預設安裝目錄以沿用既有安裝，並在升級時移除舊版 `RaspberryAgent` 服務與 `RaspberryAgentHelper` 排程，改為安裝 `RaspAgent` 服務與 `RaspAgentHelper` 排程。

## 需求

- 執行 Linux（`amd64` 或 `arm64`，含 Raspberry Pi）或 Windows x64 的電腦，以及位於同一 tailnet 的手機或瀏覽器。
- 每台裝置都安裝並登入 Tailscale，加入同一個 tailnet，並在 Tailscale 管理後台啟用 MagicDNS 與 HTTPS 憑證。
- Windows 安裝程式已附帶 Claude Code ACP 轉接器所需的專用 Node.js LTS／`npx`，在 Windows 上不必手動安裝 Node.js。Claude Code CLI 若未安裝，首次使用時會自動安裝；使用自有服務時仍須登入。
- 其他想使用的模型伺服器與 AI 助手須另行安裝。

## 安裝於 Linux

以下版本檔名均來自[發行工作流程](.github/workflows/release.yml)。工作流程只建立草稿；維護者發布版本後，使用者才能下載。請從 [Releases](https://github.com/ShiQu1218/RaspAgent/releases) 下載，並在執行前核對 `SHA256SUMS`。

請先安裝並登入 Tailscale，再以 root 權限執行 [packaging/linux/install.sh](packaging/linux/install.sh)，透過 `--user <name>` 指定執行節點的本機使用者帳號：

```sh
sudo tailscale up
sudo bash install.sh --user "$USER"
```

`install.sh --user <name>` 會將 `raspagent` 執行檔（`raspagent-linux-amd64` 或 `raspagent-linux-arm64`）複製到 `/usr/local/bin/raspagent`，建立擁有者為 `<name>` 的 `/var/lib/raspagent` 並寫入 `/etc/raspagent/node.yaml`（`data_dir: /var/lib/raspagent`），執行 `tailscale set --operator=<name>`，安裝並啟動 [packaging/linux/raspagent.service](packaging/linux/raspagent.service)，最後印出網站網址（`https://<DNSName>:8443`）。若未使用 root 或 `tailscale status` 失敗則會拒絕執行。

## 首次使用與 Windows 安裝

從已連上 Tailscale 且登入為擁有者帳號的裝置，開啟節點的 HTTPS 網址，例如 `https://<your-node>.<tailnet>.ts.net:8443`。節點僅接受 tailnet 擁有者（或標籤裝置在 `node.yaml` 中指定的 `owner_login`）的請求。

Windows 安裝程式由 [packaging/windows/setup.iss](packaging/windows/setup.iss) 建置：

1. 在電腦安裝並登入 Tailscale，並確認 tailnet 已啟用 MagicDNS 與 HTTPS 憑證。
2. 從發行版本下載並執行 `RaspAgentSetup.exe`，需要系統管理員權限。
3. 未簽署的安裝程式可能觸發 Windows SmartScreen，顯示「Windows 已保護您的電腦」。確認下載來源與校驗碼，且信任此檔案後，可選擇「其他資訊 → 仍要執行」。不要全面停用 SmartScreen。
4. 選擇是否讓 Tailscale 在 Windows 登入畫面持續執行（`tailscale set --unattended`），以及是否啟用網卡喚醒並關閉快速啟動。兩項變更都需要你的同意。BIOS 設定仍須手動調整。
5. 安裝程式若偵測到舊版 `RaspberryAgent` 服務與 `RaspberryAgentHelper` 排程工作，會先停止並刪除，接著安裝 `raspagent.exe`、建立並啟動 `RaspAgent` 服務（自動啟動、`LocalSystem`）與 `RaspAgentHelper` 登入排程，並在 `%ProgramData%\RaspAgent\node.yaml` 尚不存在時寫入設定（`data_dir: C:\ProgramData\RaspAgent\data`）。服務日誌寫入 `%ProgramData%\RaspAgent\node.log`。安裝過程不再詢問 Hub 網址或配對碼。
6. 如有需要請登出再登入，以啟動安裝程式登記的工作階段輔助程式。本機模型、電腦上的 AI 助手、指令與剪貼簿操作都需要已登入的使用者。請參閱[疑難排解](docs/troubleshooting.md)。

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

### HDMI screen capture

Screen capture is available in **Settings > Screen capture** and is off by default. An HDMI capture card on the Pi lets the website and authorized external AI MCP clients view the selected PC's screen even when its Agent is offline. All visible private content is exposed when enabled. Replug the GC553 or reboot after the installer configures ffmpeg and USB quirks. See [troubleshooting](docs/troubleshooting.md#hdmi-capture-states) and [security](docs/security.md#hdmi-screen-capture). Website-started ACP agents do not automatically receive MCP tools.
