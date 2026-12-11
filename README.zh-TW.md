# SNI Gateway

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[English](README.md)

依照網域名稱，將 HTTPS 連線送往不同的 VPN 出口。SNI Gateway 使用 Go 入口，**供應商與自訂 VPN 出口皆由 sing-box 處理**，並提供網頁介面管理出口、路由規則、訂閱及發布。

閘道讀取 TLS 的伺服器名稱指示（SNI），依已發布的規則選擇出口，再透過 VPN 轉送原始連線。TLS 連線維持在用戶端與目的網站之間，閘道不需要網站憑證或私鑰。

## 架構

```mermaid
flowchart LR
    Client[HTTPS 用戶端] -->|TCP 443 / TLS SNI| Gateway[Go SNI 入口]
    Gateway -->|vpn-net 上的 SOCKS5| Exit[每個出口的 sing-box]
    Exit -->|WireGuard 或 OpenVPN| VPN[VPN 伺服器]
    VPN --> Website[目的網站]
    Admin[管理介面 / API] -->|發布規則| Gateway
    Admin --> Database[(PostgreSQL)]
```

Docker Compose 執行後端與 PostgreSQL。後端提供建置完成的 React 介面，為每個出口管理一個 `singbox-<出口名稱>` 容器，並在發布時切換至準備完成的路由表。

| 連接埠 | 用途 |
| --- | --- |
| 主機 TCP 80 | 允許的來源與符合規則的網域會轉至 HTTPS |
| 主機 TCP 443 | 允許的來源依已發布的 SNI 規則轉送 TLS |
| `127.0.0.1:8080` | 管理介面與 API |
| 容器 TCP 1080 | 各出口在私有 `vpn-net` 網路上的 SOCKS 入口，不對主機公開 |

目的網站的 DNS 查詢經由選定的 VPN。若自訂 OpenVPN 設定以網域名稱指定 VPN 伺服器，建立通道前會先使用本機 DNS 解析該伺服器。

## 需求

- Docker 與支援 `up --wait` 的 Docker Compose v2，以及能存取 Docker daemon 的帳號。
- 安裝需要 Bash 與 OpenSSL；更新需要 Git 與 `flock`。
- 主機 TCP 80、443 及本機回環位址的 8080 連接埠可用。
- VPN 認證資料，或完整的自訂 WireGuard／OpenVPN 設定。

安裝時會從 GHCR 拉取包含前後端的版本映像。只有在主機進行本機開發時，才需要另行安裝 Go 與 Node.js。

## 安裝

在專案目錄執行：

```bash
./sni-gateway.sh install
```

預設映像須先發佈 v1.2.0 版本（linux/amd64）。本機開發可執行 `./sni-gateway.sh install --source-build`。私有鏡像或固定 digest 可在 `.env` 設定 `SNI_GATEWAY_IMAGE`。舊部署過渡與回滾步驟見[映像更新指南](docs/UPDATES.md#release-images)。

若尚無 `.env`，安裝程式會建立權限受限的檔案、產生隨機管理員認證資料，並啟用國家資料庫自動更新。接著會拉取指定版本的程式映像、準備後端指定的 sing-box 映像，並等待 Compose 健康檢查通過。已有的 `.env` 會保留，程式會驗證其中的認證設定。

開啟 `http://127.0.0.1:8080`，使用 `.env` 中的 `ADMIN_USERNAME` 與 `ADMIN_PASSWORD` 登入。遠端主機可使用 SSH 轉送管理連接埠：

```bash
ssh -L 8080:127.0.0.1:8080 user@gateway-host
```

接著開啟相同的本機網址。`.env` 與資料庫備份含有認證資料和 VPN 設定，請妥善保管。

## 設定路由

1. **建立出口。** 選擇內建供應商、國家或城市，以及 WireGuard 或 OpenVPN，再填入畫面要求的認證資料。使用自己的 VPN 伺服器時，選擇 **Custom configuration**，匯入 WireGuard `.conf`，或包含必要憑證與金鑰的可攜式 OpenVPN `.ovpn` 設定。
2. **確認出口。** 啟動時會透過 VPN 探測公網 IP。**Running** 表示探測成功；**Unhealthy** 表示失敗。**Check status** 會重新探測目前連線。受管理的 sing-box 出口會停用連線日誌。
3. **新增規則。** 將精確網域或網域尾碼對應至出口。在 **Rules** 按 **New folder** 建立資料夾，就能在新增或編輯手動規則時選擇歸檔位置，也可在指定資料夾內搜尋。刪除資料夾會把其中的規則移至 **Unfiled**。
4. **發布。** 在**發布**頁驗證並發布已儲存的規則。新連線會立即使用已發布的路由表；回復功能可還原上一版。訂閱同步也能發布更新。
5. **啟用存取控制。** 前往 **Access Control** 新增信任的來源公網 IP 或 CIDR，勾選強制執行並儲存。全新安裝在完成此步驟前會阻擋轉送。
6. **將用戶端流量送往閘道。** 設定用戶端 DNS 或 hosts，讓指定網域指向閘道，再以 HTTPS 存取。

認證資料依供應商與協定而異：OpenVPN 可能需要服務專用帳密及用戶端憑證；WireGuard 需要私鑰，部分供應商還需要通道位址與預共享金鑰。介面會顯示必要欄位。

供應商自動選擇模式會依已選城市篩選端點；未選城市時則使用國家。每次連線最多實測四個候選端點，測量從建立容器到成功取得公網 IP 的耗時，選擇最快成功的端點；正式連線失敗時，會嘗試其他已測試成功的候選。每次試連的公網 IP 探測最多 40 秒，整次連線流程上限為五分鐘；比較範圍僅限抽測的候選端點。**Restart** 會重新選擇；**Check status** 只探測目前端點。畫面中的公網 IP 是實測出口位址，可能與目錄中的 VPN 端點 IP 不同。

WireGuard 環境變數 YAML 與 OpenVPN YAML 是本程式的匯入／匯出格式，並非可獨立使用的 Compose 檔案。請參閱 [API 文件](docs/API.md)中的請求範例。

### 使用 DDNS 網域連接 WireGuard 出口

SNI Gateway 以 WireGuard 用戶端身分連接你的 VPN 伺服器。選擇 **Custom configuration**，匯入用戶端設定檔（例如 `wg0.conf`），並在 `[Peer]` 區段填入以下設定。

```ini
Endpoint = vpn.example.com:51820
```

請將 DDNS 網域指向出口容器可連線的 VPN 伺服器位址，並填入伺服器的 WireGuard UDP 連接埠。也可直接在 **Endpoint address** 貼上 `vpn.example.com:51820`。若網域只有 AAAA 記錄，出口容器需要能連通 IPv6。sing-box 使用出口容器的 DNS 解析對端網域，發起交握時可重新查詢。經由出口轉送的流量仍透過 VPN 查詢 DNS。

閘道會檢查使用主機名的自訂 WireGuard 出口。確認 DNS 位址變更且連續兩次 VPN 探測失敗後，會嘗試重啟受影響的容器一次。後端啟動後的第一次解析結果會建立比對基準。也可按 **Restart** 立即重試。

匯入時會保留 `[Interface]` 的 `MTU` 與 `[Peer]` 的 `PersistentKeepalive`，可在 **Advanced settings** 編輯。配合網路路徑的 MTU 可減少封包分段或傳輸停滯，Keepalive 可在閒置時維持 NAT 對應。

## 存取控制

閘道先檢查 HTTP 和 TLS 連線的直接來源 IP，再比對已發布的網域規則。可選擇使用本機 DB-IP Country Lite 資料庫篩選來源國家或地區。啟用國家篩選後，資料庫缺失、過期或查無國家都會拒絕連線。

已有發布路由的部署可保留原本的轉送行為，介面會顯示未受保護的警告。請在 **Access Control** 設定信任來源並啟用強制執行。升級後請重啟使用中的 VPN 出口以載入目的位址限制。管理介面仍可透過主機的 `127.0.0.1:8080` 存取。

[設定、升級與疑難排解（英文）](docs/ACCESS-CONTROL.md)

### 國家資料庫與授權

後端會自動下載並更新 DB-IP Country Lite，無需額外容器。支援 IP 限制、IP 與國家同時限制、以及明確啟用僅國家授權。僅國家授權並非私人身分驗證，可能不符合 VPS 供應商規則。現有政策升級時不會自動擴大授權。

## 設定

在安裝或套用更新前編輯 `.env`：

| 變數 | 預設值／行為 |
| --- | --- |
| `ADMIN_USERNAME` | 首次安裝為 `admin` |
| `ADMIN_PASSWORD` | 首次安裝隨機產生 |
| `JWT_SECRET` | 首次安裝隨機產生 |
| `TLS_IDLE_TIMEOUT` | `5m`；雙向都沒有流量達此時間後關閉 TLS 連線 |
| `TLS_MAX_CONNECTIONS` | `2048`，所有出口共用的同時 TCP/TLS 連線上限 |
| `GEOIP_AUTO_UPDATE` | `true`，自動下載及更新國家資料庫 |
| `GEOIP_RELOAD_INTERVAL` | `24h` |
| `GEOIP_MAX_AGE` | `1080h`（45 日） |
| `EXIT_RESTART_CRON` | `@every 12h`；設為 `disabled` 可停用定期重啟出口 |
| `WIREGUARD_DDNS_CHECK_INTERVAL` | `30s`，設為 `0` 可停用 DNS 換址後的自動重連 |
| `PROVIDER_CATALOG_UPDATE_INTERVAL` | `24h` |

已發布的路由快照與供應商目錄快取儲存在 `published_routes` volume，PostgreSQL 使用 `postgres_data`。後端透過 Docker socket 建立、檢查及停止出口容器。

## 維運

```bash
# 檢查更新，不變更部署
./sni-gateway.sh update --check

# 備份 PostgreSQL、更新追蹤分支、拉取映像並等待健康檢查
./sni-gateway.sh update --apply

# 檢查程式與 VPN 出口；將 EXIT_NAME 換成出口名稱
docker compose ps
docker compose logs --tail=100 backend
docker logs --tail=100 singbox-EXIT_NAME

# 停止受管理的出口與 Compose 服務
./scripts/stop.sh
```

從舊版就地升級到功能分支，請參閱[切換部署分支](docs/UPDATES.md#switch-an-existing-deployment-to-another-branch)。

更新程式會保留資料庫及路由 volume。現有 VPN 容器會繼續使用原本映像，直到重新啟動；更新映像後，請在介面使用 **Restart**。自動更新、備份與復原方式見[更新文件](docs/UPDATES.md)。

Compose 健康檢查確認程式是否就緒，並不驗證 VPN 能否連至目的網站。若要測試完整路徑，先建立並發布 `api.ipify.org` 的精確規則，再將下列 `GATEWAY_IP` 換成閘道 IP 後執行：

```bash
curl --noproxy '*' --max-time 30 \
  --resolve api.ipify.org:443:GATEWAY_IP https://api.ipify.org/
```

回應應為所選 VPN 的公網 IP。`--resolve` 將連線送到閘道，同時保留目的網域名稱與 TLS 憑證驗證。

若 Docker socket 回報權限不足，請檢查 `docker info` 與目前登入工作階段的群組。管理員授予 Docker 存取權後，需重新登入讓群組變更生效。若程式健康但 HTTPS 失敗，請查看出口日誌並執行 **Check status**；即使容器正在執行，DNS 或通道逾時仍可能造成轉送失敗。

## 規則搜尋及監控

完成資料庫遷移後，後端會在背景以 `CREATE INDEX CONCURRENTLY` 建立出口索引及 GIN 三字組索引。後者需要 PostgreSQL 的 `pg_trgm` 擴充功能。若託管資料庫限制安裝擴充功能，可由管理員先啟用 `pg_trgm`，再重啟後端。未建立索引時仍可搜尋。首次建立會額外使用磁碟空間和 I/O。若途中中斷，請檢查 `idx_rules_exit_id` 和 `idx_rules_pattern_trgm` 的有效性，再重建失效的索引。

儀表板透過一條 PostgreSQL 查詢取得統計數字及最近一次發佈紀錄。資料庫查詢失敗時，`GET /api/stats` 會回傳 HTTP 503，畫面亦會提示目前顯示的是較早取得的資料。

## Backend v2 維運設定

沿用現有 Compose 服務、連接埠、資料卷、路由快照及 PostgreSQL 資料表，毋須 Redis。Compose 的映像標籤仍指向舊版，需自行選用本分支建置的映像才會啟用新版。升級前請備份資料庫和已發佈的路由，並保留原有映像標籤以便還原。

| 選用設定 | 預設 | 用途 |
| --- | --- | --- |
| `DB_MAX_OPEN_CONNS` / `DB_MAX_IDLE_CONNS` | 16 / 4 | 應用程式連線池上限及閒置上限。建立索引時另用一條臨時維護連線。 |
| `DB_CONN_MAX_IDLE_TIME` / `DB_CONN_MAX_LIFETIME` | 5m / 1h | 連線最長閒置時間及使用期限。 |
| `DB_STATEMENT_TIMEOUT` | 60s | 每條 SQL 的執行時限。未設定時優先採用資料庫連線字串內的值。遷移和索引建立沿用連線字串設定。 |
| `EXIT_HEALTH_INTERVAL` | 0 | 設定至少 30s 才會定期透過 VPN 出口檢查 HTTPS 連通性。先查 api.ipify.org，失敗再查 checkip.amazonaws.com。服務會看到出口 IP。 |
| `EXIT_AUTO_RECOVER` | false | 需啟用定期檢查。連續三次失敗才嘗試重啟仍運行的 VPN 容器。重試間隔由 1 分鐘倍增至最多 30 分鐘，檢查成功後重設。已停止的容器維持原狀。 |
| `EXIT_FAILOVER` | 留空 | 需啟用定期檢查。可設定 `west=east,jp=sg`。主出口建立 SOCKS 連線失敗時，可透過已發佈且最近兩個檢查週期內通過檢查的後備出口重試一次。出口地區及 IP 可能改變。既有連線不會重播，也不會改用直連。 |
| `HISTORY_RETENTION_DAYS` | 0 | 預設保留所有紀錄。正整數會在啟動及每天清理過期的出口事件和發佈歷史，保留最近一次發佈紀錄。容器日誌另行管理。 |

- **監控**　使用管理介面的 `GET /api/metrics` 及有效的管理員 Bearer JWT 擷取 Prometheus 指標。請妥善保存並在到期前更新憑證。包括 Linux 程序 CPU、Go 記憶體、連線及流量、資料庫等待、出口失敗和後備切換。延遲是經出口完成 HTTPS 檢查所需的時間，請同時查看檢查結果及距今時間。
- **分頁**　先呼叫 `GET /api/rules?cursor=start&limit=50`，沿用相同篩選條件並將 `next_cursor` 傳入下一次的 `cursor`，直至傳回空字串。不要混用頁碼和游標。原有陣列及頁碼格式保留。修改優先次序後請重新查詢。
- **訂閱**　最多並行下載四個不同來源。自動發佈僅更新該訂閱與必要出口，保留已發佈的手動規則。重新命名出口後請先手動發佈。無有效規則時保留舊清單。數量減少超過一半時，呼叫 `POST /api/subscriptions/{id}/sync` 可取得 HTTP 409、前後數量及 SHA-256。核對原始檔案後，透過 `X-Confirm-Subscription-SHA256` 標頭提交已審核的摘要，再呼叫同一 API。檔案改變後須重新確認。現有介面可發起同步，大幅刪減的確認透過 API 進行。
- **草稿**　路由測試的獨立快取有效期為 30 秒。應用程式修改路由後會即時清除快取。待發佈狀態比對路由內容摘要，最多五分鐘重新檢查一次外部資料庫變更。每個快照資料卷只應供一個寫入實例使用。
- **壓力測試**　CI 使用本機模擬出口測試 1,000、5,000 和 10,000 條並行連線，另測最多 20 萬條模擬規則。可於具備至少 65,536 個可用檔案描述符的獨立 Linux 測試機，在 backend 目錄執行 `SNI_LOAD_TEST=1 go test -v -run TestLoopbackRelayLoad ./internal/gateway`。正式環境預設連線上限維持 2,048。

## 開發驗證

建議使用 Go 1.27 最新修補版本及 Node.js 22.12 或以上。CI 會以獨立的 PostgreSQL 16 資料庫執行整合測試。在本機執行時，可設定 `SNI_TEST_DATABASE_URL` 指向允許建立 `pg_trgm` 的專用測試資料庫。

```bash
(cd backend && go test -race ./... && go vet ./...)
python3 -m unittest discover -s scripts/tests -v
bash -n sni-gateway.sh
(cd frontend && npm ci && npm audit && npm run test:licenses && node --experimental-strip-types --test build/exit-config.test.mjs && npm run build)

# 透過 Docker 建置完整程式
docker build -f backend/Dockerfile -t sni-gateway-local:dev .
```

單元測試與映像建置不會建立真實 VPN 通道。完整驗證還需要可用的 VPN 出口，以及上述經由規則轉送的 HTTPS 請求。

## 支援範圍

支援帶有 SNI 的 TCP HTTPS，不轉送 QUIC／HTTP3 或沒有 SNI 的 TLS 連線。一般 HTTP 僅對符合規則的網域重新導向 HTTPS。閒置 TLS 連線依 `TLS_IDLE_TIMEOUT` 關閉，閘道停止時也會關閉現有 TLS 連線。

儀表板會顯示 TLS 連線使用量，以及後端啟動後因額滿而拒絕的連線數。等待 ClientHello 或 SOCKS 連線也會佔用名額。若要測試提高上限，可在 `.env` 設定 `TLS_MAX_CONNECTIONS=4096`，再執行 `docker compose up -d --no-build backend` 重建後端。後端每條已建立的連線會使用兩個 socket 描述符，程序需要額外預留。以 4,096 條連線估計，雙向轉送緩衝區約佔 256 MiB，另有 socket、執行環境及 VPN 的用量。正式調高前，請分別測試持續流量及突發連線。

## 授權

Copyright (c) 2026 SNI Gateway contributors.

SNI Gateway 原創程式碼採用 [MIT License](LICENSE)。第三方元件保留各自授權，
詳見[第三方聲明](THIRD_PARTY_NOTICES.md)與
[前端完整授權文字](backend/public/THIRD_PARTY_NOTICES.txt)。
sing-box 是獨立元件，維持 GPL-3.0-or-later 授權。

## 供應商資料與授權

供應商選單使用內建的 [Gluetun 伺服器資料](https://github.com/qdm12/gluetun-servers)快照，並在啟動時及設定的週期檢查目錄更新。OpenVPN 公開 CA 與 TLS 範本取自 Gluetun 供應商定義。VPN 流量由 sing-box 處理。

可從本機上游專案更新內建資料：

```bash
python3 scripts/update_provider_catalog.py /path/to/gluetun-servers
python3 scripts/update_openvpn_templates.py /path/to/gluetun
```

授權文件：[伺服器目錄](backend/internal/catalog/data/LICENSE.gluetun-servers)、[供應商範本](backend/internal/provider/data/LICENSE.gluetun)。舊版[發行說明](docs/releases/v1.1.md)描述的是該版本的架構。
