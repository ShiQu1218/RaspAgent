# RaspAgent

[English](README.md)

透過 Raspberry Pi 上的私人網站，用手機喚醒、監控及關閉 Windows 電腦，也能傳送檔案、與本機模型聊天，以及執行自行設定的 AI 代理。所有裝置都必須使用 Tailscale；網站不對外公開，也不提供區域網路直接存取。

**實機驗證狀態：**安裝程式的完整流程、實體 Pi 上的版本更新與回復，以及 Android 瀏覽器，均尚未完成實機驗證。

Windows 保留原有 `RaspberryAgent` 服務、排程、管線與目錄識別碼、防火牆規則名稱及安裝程式識別碼，讓升級沿用既有安裝與配對設定；產品顯示名稱為 RaspAgent。

## 需求

- Raspberry Pi 5，使用 64 位元 Debian 系統執行 Hub。映像檔建置使用 Raspberry Pi OS Bookworm arm64。
- Windows x64 電腦，以及具備瀏覽器的手機。
- 每台裝置都安裝並登入 Tailscale，加入同一個 tailnet（Tailscale 私人網路）。
- Pi 與電腦位於同一個區域網路。電腦必須使用有線乙太網路，且 BIOS/UEFI 支援 Wake-on-LAN；不支援透過 Wi-Fi 喚醒。
- 執行 Claude Code ACP 轉接器的機器必須安裝 Node.js，包含 `npx`。使用 Claude Code 自有服務時，也要在該機器安裝並登入 Claude Code。
- 想使用的模型伺服器與代理須另行安裝。電源控制、監控與檔案傳輸不需要它們。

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

第一次開啟時會進入設定精靈：登記擁有者、安裝到 Windows、用代碼配對、確認 BIOS 喚醒設定並測試喚醒，再選擇是否加入共用資料夾、引擎與 MCP 存取。中途可以離開，之後在同一個瀏覽器繼續。

Windows 安裝程式由 [packaging/windows/setup.iss](packaging/windows/setup.iss) 建置：

1. 在電腦安裝並登入 Tailscale。
2. 從發行版本下載並執行 `RaspAgentSetup.exe`，需要系統管理員權限。
3. 未簽署的安裝程式可能觸發 Windows SmartScreen，顯示「Windows 已保護您的電腦」。確認下載來源與校驗碼，且信任此檔案後，可選擇「其他資訊 → 仍要執行」。不要全面停用 SmartScreen。
4. 輸入不含連接埠的 Hub HTTPS 網址與有效配對碼。精靈的配對步驟會顯示這兩項。
5. 選擇是否讓 Tailscale 在 Windows 登入畫面持續執行，以及是否啟用網卡喚醒並關閉快速啟動。兩項變更都需要你的同意。BIOS 設定仍須手動調整。
6. 登出再登入，啟動安裝程式登記的工作階段輔助程式。引擎、電腦上的代理、指令與剪貼簿操作都需要已登入的使用者。

配對碼有效期限為 10 分鐘，只能使用一次；失敗五次後失效。安裝程式允許輸入新碼重試。請參閱[疑難排解](docs/troubleshooting.md)。

## 從網站新增引擎與代理

**引擎**透過 OpenAI 相容 API 提供模型。**代理**透過標準輸入／輸出的 ACP 協定執行工作。系統沒有寫死 LM Studio、Claude Code 或 Hermes：範本只會預填可編輯欄位。指令在選定的電腦或 Pi 執行；儲存範本不會安裝軟體。

### 引擎

在「設定 → 引擎」新增引擎，並選擇執行主機。

- **LM Studio：**先安裝 LM Studio，讓已登入的電腦使用者能執行 `lms`，再選擇範本。範本使用 `lms server start`、`lms server stop`、健康檢查網址 `http://127.0.0.1:1234/v1/models`、API 基底網址 `http://127.0.0.1:1234/v1`，以及 `lms load {model} --context-length {context} -y`，上下文長度為 `64000`。檢查、儲存並啟動。
- **自訂伺服器：**填入名稱、主機、實際啟動指令、選填的停止指令、健康檢查網址與 OpenAI 相容 API 基底網址。網址必須使用 `127.0.0.1` 等明確的回送位址，不能使用 `localhost` 或區域網路位址。必要時在進階設定填入絕對工作目錄與模型列出／載入指令。載入指令可使用 `{model}` 與 `{context}`。伺服器應僅監聽回送位址。

### 代理

在「設定 → 代理」新增代理，檢查指令與主機，按下「測試」後儲存。測試會執行草稿中的指令，請只使用可信任的指令。

- **Claude Code：**範本執行 `npx --yes @agentclientprotocol/claude-agent-acp@0.100.0`，該主機必須能使用 Node.js。選擇 **Claude Code + local model**，會在進階設定預填 `ANTHROPIC_BASE_URL={apiRoot}`、`ANTHROPIC_AUTH_TOKEN=local` 與 `ANTHROPIC_MODEL={model}`。
- **Hermes：**為選用元件，基本安裝不會安裝它。在 Pi 下載並檢查發行版本的 `install-hermes.sh`，將預留文字換成可信任的確切標籤或提交：

  ```sh
  sudo env HERMES_REF='<exact-tag-or-commit>' bash install-hermes.sh --yes
  ```

  [腳本](packaging/pi/install-hermes.sh)會以 root 擁有的安裝取代 `/opt/hermes`，不會排程自動更新；請保持 Hermes 自動更新關閉。腳本未設定上游自動更新選項，因此無法從本專案確認該設定。規格記錄曾使用 Hermes `0.22.6` 進行驗證，但本專案未確認其上游標籤的實際拼法。選擇 Hermes 代理範本（`hermes acp`，主機為 Pi），測試並儲存。本機模型的環境變數可自行編輯。

Pi 上的代理與指令以無特權的 `raspagent-exec` 帳號執行，與 Hub 的 `raspagent` 帳號分離。電腦上的代理使用已登入使用者的權限。代理自行決定何時詢問；手機提示不是安全邊界。啟用前請閱讀[安全說明](docs/security.md)。

在聊天頁先選代理，再選代理自己的模型或本機模型；不選代理則直接與模型聊天。選擇本機模型時會啟動引擎並執行設定的載入指令。同時只執行一個本機模型。

## 功能與限制

- 喚醒、關閉及重新啟動已配對的電腦，顯示是否有使用者登入。
- 電腦與 Pi 的即時指標；有 `nvidia-smi` 時提供 NVIDIA GPU 指標。不儲存指標歷史。
- 可編輯的引擎與 ACP 代理、模型選擇、串流聊天及代理權限提示。不提供推播通知。
- 共用資料夾的檔案上傳／下載、資料夾 zip 傳輸、新增資料夾、相機上傳與聊天附件。不支援續傳。
- 由使用者按鈕觸發的文字剪貼簿交換，需要電腦已有使用者登入。
- 各 AI 用戶端專屬的 MCP 權杖、權限、網站核准及保留 30 天的稽核紀錄。MCP 端點為 `https://<your-pi>.tailnet.ts.net/mcp`。在設定中建立 AI 用戶端，即可取得權杖與可複製的 Claude Code 連線指令。
- 英文與繁體中文介面。僅支援一台電腦與一位擁有者；不提供畫面檢視、遠端登入或強制斷電。

[疑難排解](docs/troubleshooting.md) · [安全與漏洞回報](docs/security.md) · [GPL-3.0 授權](LICENSE)
