# NV の Windows 性能・設計レビュー

対象は 5865f05、Go 1.26.9、Ebitengine v2.8.8、EbitenUI v0.7.3。Windows amd64 の native_decode を中心に、静止画の閲覧、連続ページ送り、拡大、書庫、複数モニターを想定した。行番号は調査時点のもの。以下で Ebitengine のパスはモジュール直下からの相対パス。

## 実装後の追記

Windows では Win32 + Direct2D 版を既定にした。[Windows 既定版の検証記録](windows-default.ja.md)に、現在の使い方、切り替え時の注意点と実測値をまとめた。

[改善後の Windows 実測と画質評価](win32-results.ja.md) に、通常版と Win32 版の比較、縮小時のモアレ、ARM64 での結果、メモリ上限の範囲と追試手順をまとめた。以下の実験版の記述は試作開始時点の記録である。

実験版 `cmd/nvwin` を追加した。起動方法と機能差は [README](../README.md#usage) を参照。以下のレビュー本文は変更前の版を対象としている。書庫処理は現在 `internal/collection/` にあり、ZIP・7z の 64 MiB 以下のエントリでサイズ指定読み込みを使用する。64 MiB は事前確保の閾値であり、総メモリの上限ではない。

Windows x64 でテスト ZIP の起動と終了を確認した。非表示ウィンドウでは 2 ページ、4 方向の回転、幅 32769 の分割、非同期読み込み通知を検証した。4096² の RGBA を渡した BenchmarkDirect2DUpload は 5 回 × 3 組で 6.33、6.90、6.20 ms/回、Go 側は 0 B/op。Direct2D 側の確保量、GPU 完了時間、実 VRAM、最終画質は未測定。ARM64 の GUI はクロスビルドまで。既存版との速度差の確定には同条件での比較が必要。

## 判断

**Windows を主用途にするなら、画像の管理と表示計算を Ebitengine から切り離す価値が高い。Windows 専用の比較対象には Win32 + Direct2D + DirectWrite を選ぶ。** 製品版の切り替えは、現行版を改善した後も転送、常駐量、待機中の消費が目標を超えるかで判断する。先読みや書庫の問題はどちらの実装でも残る。

| 優先 | 症状・条件 | 初手 | 根拠 |
|---|---|---|---|
| 最優先 | 4096 角・8192 角でメモリが急増、機器によっては上限超過 | 単一テクスチャの形式と分割を寸法別に選択 | 依存コードと寸法計算 |
| 最優先 | 巨大 PNG/JXL、書庫で割当に歯止めがない | 読み込み・デコード前の予算、先読みの抑制 | 実装、PNG 割当実測 |
| 最優先 | 見開きで表示を見た時点と「次へ」の移動量がずれる | 提示済みのページを基準に移動 | navlogic で分岐を再現 |
| 高 | 起動・ジャンプ・連打後に今見たいページが遅い | 表示要求を先に発行、待ち行列の昇格と破棄 | 実装、遅延量は未測定 |
| 高 | DPI 変更、リサイズ、回転、縮小版からの差し替えで倍率不整合 | 変換と必要画素数を同じ計算から作る | 実装と計算例 |
| 高 | ZIP 読み込み、縮小 JPEG の反復処理 | サイズ指定読み込み、WIC の再初期化削減 | ZIP 模擬実測、WIC 静的調査 |
| 中 | ソート、書庫再走査、二重起動転送で待つ | 一覧スナップショット、非同期列挙、IPC の期限 | 実装 |
| 比較検証 | 待機 CPU、転送コピー、OS 統合 | 同じデコード結果で Windows 描画を比較 | 実機評価が必要 |

## 1. Ebitengine の採用を見直す

### 画像 1 枚の実際の経路

1. 通常ファイルは native ビルドで全体を os.ReadFile。書庫は展開結果を []byte にする。Go のスライス引き渡しや bytes.NewReader 自体は画素を複製しない。
2. WIC と libwebp は Go が確保した出力先へ直接書く。密な premultiplied RGBA をそのまま image.RGBA で包む方針は良い。PNG の一時領域と JXL の型変換は別途必要になる。
3. image.go:1251,1381 → Ebitengine image.go:1277–1306 → imagetobytes.go。密な RGBA は Pix を返す。NRGBA、NRGBA64、YCbCr 等は通常、別の RGBA に draw.Draw する。タイルでは NV が先に変換する。
4. internal/atlas/image.go:462–539。フレーム外の書き込みは一度コピーして次のフレームに持ち越す。フレーム内でも ManagedBytes へコピーする。通常画像は余白付きの行コピー、Unmanaged でもコピーがある。ワーカーがどちらに入るかはタイミング次第。**「ゼロコピー」が成立するのは型変換を省く区間だけ**。WritePixels への単純な書き換えではこの処理は残る。
5. DirectX バックエンドの既定は 11。internal/graphicsdriver/directx/image11_windows.go:138 は UpdateSubresource、image12_windows.go:162–212 は転送用メモリへ行コピーする。ドライバー内のコピー回数は未計測。NV の upload_ms は GPU 完了時間を表さない。

**境界をまたぐ費用**。通常画像はアトラス用に幅・高さとも +1。新規アトラスは両辺を倍増させて割り当てる。専用の Unmanaged は +1 がなく、DirectX 側では各辺が 2 の累乗に切り上がる。根拠は internal/atlas/image.go:220,670–738、internal/graphics/math.go:18、internal/graphicsdriver/directx/graphics11_windows.go:405,493。

| 入力 | RGBA 本体 | 新規通常アトラスの例 | Unmanaged 単体 | 現行の既定分岐 |
|---|---:|---:|---:|---|
| 3840×2160 | 31.6 MiB | 4096²、64 MiB | 64 MiB | 通常 |
| 4096×4096 | 64 MiB | 8192²、256 MiB | 64 MiB | 通常 |
| 6000×4000 | 91.6 MiB | 8192×4096、128 MiB | 128 MiB | 通常 |
| 8192×8192 | 256 MiB | 16384²、1024 MiB | 256 MiB | 通常 |

RGBA8 基底面だけの計算。既存アトラスの空き、他画像との共有、ミップマップ、画面用バッファ、ドライバーの常駐管理で差が出る。表の通常アトラス列を枚数倍して実 VRAM とみなすことはできない。逆に小画像まで専用化すると共有の利点を失う。

image.go:66,1214,1396 では上限取得が常に失敗し、既定は 8192 **超**で分割する。D3D11 feature level 10_0/10_1 の上限は 8192。通常画像の 8192+1 は収まらない。フレーム外なら実際の割当が遅延し、呼び出し元の recover の範囲外で失敗し得る。実機クラッシュは未確認。上限値でわざと失敗させる設計は避けたい。

- まず 4095/4096/4097、8191/8192/8193 の正方形と長辺のみ境界の画像で検証する。大画像で +1 が面積を倍増させる場合は Unmanaged、保守的な上限を超える場合は事前分割。既存設定 max_image_dimension=4095 で分割の比較ができる。これは最適値の断定ではない。
- 分割は万能ではない。4096 角を現行の 2046 画素単位で切ると 3×3 枚になる。細い端の増加、転送回数、縮小時の継ぎ目とパン速度も測る。タイルの作業バッファを 1 個に抑えた実装は維持する。
- 画面外のタイルも renderer.go:471–478 で全件送信する。まず逆変換した可視範囲で候補を絞る。次に生成・転送も可視部分と隣接部分だけにする。全画面縮小には低解像度の全体像を別に用意する。全体デコードしかできない形式では CPU のピークは別途残る。

### 静止中と Windows ネイティブ化

startup.go:170 と game_loop.go:47–90 の描画省略は有効。Ebitengine internal/ui/context.go:102–260 でも未変更が 4 回続くと通常の最終描画と swap を省き、待ちを入れる。一方で GLFW のイベント確認、Layout、Update、UIController.Update 等は継続する。背景実行も既定で有効。静止中に毎回全画面を GPU 転送しているという根拠はない。旧 FPSModeVsyncOffMinimum と ScheduleFrame はこの版ですでに非推奨。停止を強めると、別プロセスからの open、ロード完了、通知消去、カーソル点滅の起床が必要になる。

| 候補 | 何を改善できるか | 負担・残る問題 |
|---|---|---|
| Ebitengine 継続 | 現在の UI、Linux、入力を維持。専用テクスチャと転送量制限を早く試せる | アトラス内部コピー、寸法丸め、イベントループへの制約 |
| Win32 + Direct2D + DirectWrite | ウィンドウメッセージとロード完了で起床。画像サイズと転送範囲を直接指定し、文字と画像を合成 | EbitenUI、キー変換、DPI、IME、フルスクリーン、デバイス再作成の移植。GPU 転送と内部確保は残る |
| Win32 + D3D11 + 必要に応じて Direct2D | タイル常駐、更新範囲、縮小フィルタや色変換を詳細に制御 | シェーダー、同期、デバイス喪失、文字・UI を保守。Direct2D 試作で具体的な不足が出た時に検討 |
| Ebitengine のフォーク | 既存 UI のまま内部割当やコピーを変更できる | アトラス、復元、遅延命令、複数 OS の前提を追い続ける。恒久策としては優先度が低い |

**試作範囲**。別プロセスの小さな Windows ビューアで同一の RGBA を表示し、等倍・縮小・見開き・パン・回転を比較する。既存 C++/cgo の境界を使い、UI スレッドにウィンドウと描画資源を集約。Go 側からはページ単位またはタイル単位で同期的に画素を渡し、戻った後に Go ポインタを保持しない。Win32 メッセージには完了キューの起床だけを載せる。設定と Help は製品移行時に別ウィンドウ化も検討する。現行の actionDefinitions、settingSpec、設定 JSON は移植対象から極力外す。

最初は両者で同じ画素形式を使う。次に WIC の PBGRA、libwebp の premultiplied BGRA、PNG 出力順の切替を一組として評価する。描画側だけ変更して全画素の赤青交換を追加すると効果を打ち消す可能性がある。半透明の縁、16 bit 階調、ICC、EXIF 回転の期待値を固定して比較する。これらは画質確認項目で、現状の全形式で不具合を確認したわけではない。

## 2. デコードとメモリ

### 枚数 LRU からバイト予算へ

既定は 16 エントリ、先読み 4（config.go:230–237）。image.go:549,606,746,1099 の LRU には表示中の退避分、デコード作業領域、転送待ちが含まれない。縮小版と原寸版は交換時に共存し、表示中の旧版は次の表示更新まで生き得る。見開きの左右を保持する仕様は必要。16 枚を一律に減らすと小画像の戻りが遅くなる。

- 入力の圧縮バイト、展開後の画像ファイル、デコーダ作業領域、転送待ち、GPU 推定量を別々に計上する。キューにポインタだけを渡しても参照先は生き続ける。最大件数とバイト数を併用する。
- 寸法と形式が分かった時点で必要量を安全に計算し、予約できない先読みは開始しない。表示ページだけで予算を超える場合は縮小、分割、説明付きの読み込み失敗を選び、予約待ちで固めない。予算超過エラーを他デコーダの再試行で迂回しない。
- GPU は専用テクスチャなら各辺の切り上げ後、アトラスは共有を考慮した推定値で管理する。表示中を保護し、遠い先読み、非表示の原寸版の順などで退避する。Go ヒープの統計だけでは C/C++、GPU、転送中の量を判断できない。

### 形式ごとの改善

**JPEG / WIC** — internal/imgdecode/native_windows.go:98–151、wicdecode_windows.cc の wic_pipeline、nv_wic_query_size、nv_wic_decode_rgba。原寸で 2 回、縮小目標で 3 回、COM 初期化、factory、stream、decoder、frame、converter の構築経路に入る。CopyPixels は最後の 1 回。3 回の全画素デコードという意味ではない。寸法取得時にも converter が初期化され、縮小を要求しても 1/2 が足りず原寸になるケースでも再照会する。

1. 最初の照会で原寸と縮小可否を返し、Go で ContainTarget と 1,2,4,8 の除数選択を完結。照会時には converter を作らない。奇数寸法と境界をテストする。
2. なお初期化が重ければ専用 OS スレッドで COM と factory を再利用する。呼び出しをまたいで Go の []byte を参照する stream を保存しない。スレッド固定だけではメモリの寿命は保証されない。
3. IWICBitmapScaler の出力が小さいことだけではコーデック内部の DCT 縮小を証明できない。Windows で CPU、時間、ピークを比較し、必要なら Linux 側と同系の TurboJPEG も比較する。静的リンク、配布サイズ、ARM64、色差を含める。
4. InitializeFromMemory の長さは DWORD へキャストされ、CopyPixels の UINT 上限判定は Go の出力確保より後。入力長・各辺・stride・合計値を変換前に検査する。全画面で渡せない場合は帯単位の出力を検討する。

**PNG** — decode.go:shouldTryNative、png_fastpath.go:30–106、native_png_fastpath.go:209–278。100 万画素以上の対象 PNG は libdeflate、対象外や失敗時は WIC、さらに登録済み Go 実装へ進む。複数 IDAT は連結し、RGBA8 なら raw が (4W+1)H、出力が 4WH。6000×4000 でこの 2 本だけで約 183 MiB。単一 IDAT は既に入力を参照する。再利用は容量上限付きで通常サイズの raw から始める。巨大バッファをプールに残すと常駐量が増える。ピーク優先なら行単位の展開器と縮小出力を比較する。libdeflate の一括展開を維持したまま raw を数行に減らすことはできない。高速経路の readPNGChunk は CRC 領域の存在を確認するが値は照合しない。破損入力をどこまで許容するかを決め、経路間の差をテストする。

**JXL と登録デコーダ** — native ビルドでは登録デコーダ専用のファイルまで全体を先読みする（decode.go:DecodeFileScaled）。通常ファイルなら先頭の形式判定後、JXL/GIF/BMP 等は開いたストリームを渡して外側の全量保持を省ける。拡張子と実データが違う場合の復帰位置もテストする。jxl v0.2.0 の jxl.go:91 と image.go:104,129 は NRGBA または NRGBA64 を返す。手元の JXL はヘッダで 10944²。出力だけで 456.9 MiB または 913.8 MiB 相当。さらに内部作業領域がある。現行ではこのサイズは分割されるため、変換先はタイル単位。すべての JXL に追加の全画面 RGBA が発生する計算は誤り。巨大画像は先読みを抑え、必要なら縮小・ストリーム出力のできる別実装を検証する。

**WebP** — native_webp.go は libwebp に縮小と premultiply を任せ、Go の出力先へ直接書く。維持したい。通常の WebP は WIC を通らない。Windows の decodeNative は拡張子とシグネチャを各 case で混在させるので、例えば WebP に .jpg が付くと JPEG の分岐が先に勝つ。既知のシグネチャを先に確定し、拡張子は不明時だけ参照する。パス全体の strings.ToLower も省ける。

## 3. 今見たいページに処理を集中させる

- **先読みの追い越し**。startup.go:98–115 と game_navigation.go:288–290 は表示要求より先に先読みを始める。image.go:647–683 のワーカーは 1 本で、すでに始めた巨大デコードは追い越せない。さらに同一 path/tier が先読み待ちなら :822 の inflight 判定で表示要求が消え、昇格しない。待機中の select も厳密な優先順ではない。起動とジャンプは表示を先にし、要求をキーで引ける待ち行列にまとめる。
- **古い仕事**。StartPreload が排出するのは計画のチャネルだけ。展開済みの preloadRequests、過去の表示 FIFO、refineRequests は残る。ReopenPaths の世代照合は別コレクションへの誤公開を防ぐが、同一コレクション内のジャンプには効かない。処理中の結果も GPU 化してから世代を再確認する。表示計画の通し番号を別に持ち、取り出し、展開後、GPU 化前で必要性を再確認する。古い計画でも現在必要な同一ページは再利用する。
- **縮小と原寸の競合**。マニュアル時の Hint{} は先読みまで原寸にする。resetZoomToInitial や replaceCollectionFromArgs では先読み用の displayBudget が以前の値のままになり得る。preloadImage は full の存在しか先に確認しないため、budget が十分でも full を別途要求し得る。表示計画と同時に予算を更新し、未表示ページには上限を設ける。原寸が成功したら古い budget の待ちも取り消す。
- **小さな拡大で原寸へ飛ぶ**。image.go:1059–1073 は不足すれば Hint{}。8000×6000 の WebP で 1600×1200 → 1601×1201 の不足なら出力は約 7.3 MiB から 183 MiB へ跳ね得る。段階的な必要解像度、リサイズ終了後の再要求、少量の余裕を組み合わせる。JPEG は実際に選べる除数へ丸める。段階を増やしても全段を保存しない。
- **不要な再描画**。publishLoadResult は先読み成功でも asyncRefresh を立てる。game_loop.go:31 で再計画しスナップショットを無効化する。複数完了はまとめられるが、別フレームなら別々に再描画する。表示中・見開き候補・再試行待ちに影響する完了だけ通知する。候補ページを除外すると見開き確定が止まる。
- **ロックと寿命**。m.mu 内から LRU の退避コールバックを経て Deallocate する。Ebitengine 側のロック待ちが表示問い合わせへ波及し得る。参照の差し替えと解放処理を分離し、最後の描画参照が外れた資源を描画側で回収する。StopPreload は cancel のみで完了待ちがない。終了後の GPU 呼び出しを防ぎつつ、時間のかかるネイティブ処理を UI スレッドで無期限に待たない。

### 見開きのページ飛び

game_navigation.go:31–41,301 と navlogic/logic.go:127。未取得の寸法を 4:3 と仮定し、次ページ移動時に最新の寸法から表示枚数を再計算する。6 ページ、先頭、見開き、閾値 1.5、先頭 700×1000 で実際の関数を呼んだ。

| 隣の寸法 | PlanDisplay の枚数 | NavigateNext の次の index |
|---|---:|---:|
| 仮の 4×3 | 1 | 1 |
| 確定した 700×1000 | 2 | 2 |

直前に表示したのが 1 枚でも、ワーカーが寸法を公開した直後、Update で asyncRefresh より先に入力を処理すると 2 枚分進み得る。逆方向では重複の可能性もある。分岐は再現済みで、実際の GUI タイミングは未再現。**最後に提示したページ ID と枚数**を移動の根拠にし、未提示の候補の寸法は次の計画に使う。単ページ強制、RTL、前へ、連打、失敗カードも含めて描画と入力の順序を固定したテストを作る。

## 4. Windows の表示とファイル操作

### DPI・回転・画素座標

- game_loop.go:Layout は論理サイズが変わった場合のみ checkDecodeBudget を呼ぶ。DPI だけが 100% → 150% になれば戻り値の画面サイズは変わるが、必要解像度の再判定は漏れる。論理サイズ変更時も checkDecodeBudget は更新前の zoomState.Level を使い、幅・高さフィットの倍率をその場では再計算しない。読み込み済みでほかにイベントがない場合をテストする。
- game_viewport.go:212 と renderer.go:303 は FitWindow の拡大制限の順序が違う。論理 1200×800、倍率 150%、非全画面、1000×700 の画像なら前者は 1.5、後者は 1.0。描画上の実寸と内部状態がずれる。回転 90°/270° でも decodeBudgetHint は軸を入れ替えない。見開きの半幅仮定も左右の解像度が違えば実際の配分とずれる。
- renderer.go:403–410,436–496 は幅比を Y にも適用する。例えば 101×8000 を WIC の 1/8 で 13×1000 にすると、縦は元座標換算で 7769.2 になり、画面倍率 1/8 でも下端が約 29 px ずれる。X と Y を独立に戻し、単一画像とタイルの双方で四隅をテストする。隣接タイルの境界共有は維持する。

**統合案**。デバイス画素の画面サイズ、各ページの原寸、回転、反転、表示モード、パンから一度だけ配置を求める。出力はページ別の画面変換、可視原寸矩形、必要なデコード寸法、パン範囲とする。入力・エラーカード・描画・先読みが同じ結果を参照する。仮寸法では粗い予算を使い、確定後に再計算する。純粋な Go 関数にすればディスプレイなしで DPI の組み合わせを試せる。

### 書庫と Explorer 連携

1. archive.go:104,158,248 は ZIP、7z、RAR とも io.ReadAll。Go 1.26 の src/io/io.go:709 は大きな入力を複数チャンクに読み、最後に連結する。既知サイズは上限と int 変換を検査し、確保先に ReadFull、その後 EOF とチェックサムのエラーを確認する。未知サイズも上限+1 までに抑える。宣言サイズだけで巨大確保しない。
2. RAR は前方向のカーソルを戻すと再オープンする。ジャンプ先の前後を読み、直後に原寸へ再読すると繰り返し走査し得る。表示中の圧縮画像データだけを小さなバイト予算内で一時保持し、物理順と表示順を分ける。archive_cache.go:readEntry の毎回の Stat はネットワークドライブで別計測する。変更検知を無条件に削らない。
3. Go 1.26.9 の os/file_windows.go:157 → syscall/syscall_windows.go:395 の通常 open は FILE_SHARE_READ と FILE_SHARE_WRITE。書庫を最大 3 本開いたまま保持するため、Explorer でのリネームや置換に支障が出る可能性がある。表示を離れた後の時間制限付き解放、明示的な書庫クローズを検討。削除共有を許すなら置換後に旧ハンドルを再利用しない識別も必要。実機でローカルと共有ドライブを分けて確認する。
4. game_collection.go:reloadPathsForCurrentSource はソート変更のたびにディレクトリや書庫を再収集する。単一ファイルからの展開も同期。image.go:1480 の Walk は WalkDir で余計なメタデータ取得を減らせる。大きな改善は初回の列挙順を保持し、ソートは ID の並べ替えだけにすること。現在の引数ごとのソート範囲と Entry Order を維持し、再走査は明示的な更新に分ける。ソート時に新規ファイルを拾う挙動が変わるので仕様決定が必要。
5. single_instance.go:67,153–216 と single_instance_windows.go:Accept,Close。接続待ちの 3 秒は応答待ちを覆わない。受け付けは直列で、一覧収集を終えるまで返信しない。さらに Accept は pending を空にして同期 ConnectNamedPipe に入るので Close がそのハンドルを捕捉できない。処理中の接続を追跡し、キャンセル可能な I/O、受理と列挙完了の区別、失敗の表示方法を設計する。起動連打と終了を含めて検証する。
6. パスの比較は findImagePathIndex で文字列完全一致、設定ファイル別の IPC 名も Abs/Clean 後の文字列ハッシュ。大文字小文字、区切り、相対パス、別名によって同じ対象を見失い得る。まず完全一致、必要時にファイル同一性で照合する。書庫内の名前や大文字小文字を区別するディレクトリまで一律に小文字化しない。

## 5. 段階的な再設計

| 段階 | 変更単位 | 終了条件 |
|---|---|---|
| 0 | 現行版に要求 ID、収集・待機・読込・デコード・変換・転送発行・初回描画の時刻を追加 | ファイルと書庫を同じ定義で比較できる |
| 1 | 上限判定、ZIP 読み込み、WIC 照会削減、表示優先、提示済みページに基づく移動を個別に変更 | 破損 ZIP、奇数寸法、ジャンプ、見開きの再現テストが通る |
| 2 | 一覧と ID、配置計算、ロード予約と完了通知を純 Go に分離 | GPU を初期化せず要求順・キャンセル・予算をテストできる |
| 3 | Ebitengine のテクスチャ生成を描画側に集め、転送量と常駐量を制限 | 大画像で UI の停止が増えず、非表示の古い画像を転送しない |
| 4 | 同じ配置と画素で Windows 専用の比較試作 | 性能、画質、保守費を比較して UI 移植の可否を決める |

**データの受け渡し**。現在の DisplayTile が *ebiten.Image を持つため ImageManager の境界だけでは移植しにくい。コレクションは世代とページ ID を発行し、書庫内は重複名を区別できるエントリ番号も持つ。読み込み側は原寸・出力寸法・stride・画素形式・所有権付きバッファを返す。描画側は ID から自身のテクスチャを参照する。巨大な構造体をチャネルで渡す必要はなく、画素スライスと小さなメタデータを一回譲渡する。転送済み・旧世代・失敗・終了の各経路で一度だけ解放する。

転送を Update に全量移すとフレーム内コピーが入力停止に変わる。ワーカーで変換を済ませ、フレームごとのバイト・時間制限で分割して受け取る。表示中の旧画像は交換準備が整うまで残す。実行並列数を増やすのは予算導入後。書庫ハンドルは同一書庫ごとに直列所有し、libwebp 自身のスレッドも考慮する。

**後回しにするもの**。パス文字列の引数渡し、ImagePath 値のコピー、短いインターフェース呼び出し、キーバインドのマップ変更。これらが主要因という証拠はない。入力の scratch 再利用、直接描画、タイル作業領域の再利用は既にある。image.go:731 の formatMillis はログ無効時も引数評価されるので簡単にガードできるが、画像 1 枚のコストとしては小さい。

## 6. 根拠と追試

Linux amd64、Ryzen 9 7950X3D、Go 1.26.9。5 回を 1 組とし 3 組の中央値。B/op は累計 Go 割当で、ピークや GPU メモリではない。合成テストは時間の絶対値より割当と処理経路の比較に使う。

| 経路 | 時間/回 | 割当/回 | allocs/op |
|---|---:|---:|---:|
| インメモリ ZIP Store 8 MiB、ReadAll | 3.58 ms | 17,063,961 B | 36 |
| 同じ ZIP、サイズ指定と EOF 確認 | 1.41 ms | 8,388,873 B | 9 |
| 4096² NRGBA → 新規 RGBA | 84.71 ms | 64 MiB + 約 64 B | 2 |
| 4096² NRGBA64 → 新規 RGBA | 99.38 ms | 64 MiB + 約 64 B | 2 |
| 4096² RGBA → 新規 RGBA の対照 | 15.80 ms | 64 MiB + 約 64 B | 2 |
| 既存 BenchmarkDecode、synthetic_png_rgba_2048、native | 42.47 ms | 33,850,179 B | 8 |

ZIP はディスク・DEFLATE を含まない。変換はゼロ初期化入力の draw.Src。密な RGBA の通常画像は対照の draw.Draw 自体を省ける。PNG は Linux との共有高速経路を含むベンチで、Windows での経路別計測は未実施。既存の scaled ベンチは info を捨てるため、出力寸法と実際のバックエンド、フォールバック回数も記録したい。

確認済みのコマンドは次のとおり。ネットワーク取得は行わずキャッシュと既存のネイティブ依存を使用した。

```sh
go test ./navlogic ./internal/imgdecode
go test -tags native_decode ./internal/imgdecode ./navlogic
go test -tags native_decode ./internal/imgdecode -run TestDecodeConfigLargeJXLFixture -v \
  -bench '^BenchmarkDecode$/synthetic_png_rgba_2048' -benchmem -benchtime=5x -count=3
export GOOS=windows GOARCH=amd64 CGO_ENABLED=1
export CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++
go build -tags native_decode -ldflags '-H windowsgui' -o /tmp/nv-audit.exe .
go vet -tags native_decode ./...
go test -tags native_decode -c -o /tmp/nv-root-audit.test.exe .
```

### Windows amd64 での追試

WSL2 の Windows 連携で Windows 10.0.26300.10251 上の x64 バイナリを実行した。CPU は上記と同じ。native_decode の PNG、JPEG、WebP の対象テスト 7 件が各 3 回成功。合成画像の計測は各 5 回 × 3 組の中央値。Go の割当には WIC 内部のメモリは含まれない。

| 経路 | 時間/回 | Go 割当/回 |
|---|---:|---:|
| ZIP ReadAll | 1.77 ms | 16.27 MiB |
| ZIP サイズ指定 | 0.92 ms | 8.00 MiB |
| 4096² NRGBA → 新規 RGBA | 69.73 ms | 64 MiB |
| 4096² NRGBA64 → 新規 RGBA | 82.73 ms | 64 MiB |
| 4096² RGBA コピー対照 | 8.63 ms | 64 MiB |
| 2048² JPEG 原寸 | 45.91 ms | 16 MiB |
| 同 JPEG 縦横 1/2 要求 | 32.83 ms | 4 MiB |
| 2048² PNG 原寸 | 32.45 ms | 32.28 MiB |
| 同 PNG 縦横 1/2 要求 | 32.51 ms | 32.28 MiB |

JPEG で縮小要求による時間短縮は約 28.5%、Go 割当の削減は約 75%。PNG は縮小要求を無視する実装と整合する。いずれも GPU 転送やディスク読み込みを含まない。

### Windows ARM64 での追試と x64 との比較

Snapdragon X Plus（8 コア、3.30 GHz）、Windows 10.0.26300 系で測定。Zig でクロスビルドした native_decode テストと割当比較テストは、どちらも実行時に windows/arm64 と表示され PASS。外部画像に依存しない合成入力を使用した。各 5 回 × 3 組の中央値。両機は CPU、コンパイラ、電力条件などが異なるため、機種間の差を命令セットだけに帰属させない。

| 処理 | Ryzen 9 7950X3D x64 | Snapdragon X Plus ARM64 | ARM64 の Go 割当/回 |
|---|---:|---:|---:|
| JPEG 2048² 原寸 | 45.91 ms | 161.80 ms | 16 MiB |
| JPEG 縦横 1/2 要求 | 32.83 ms | 111.30 ms | 4 MiB |
| PNG 2048² 原寸 | 32.45 ms | 88.19 ms | 32.28 MiB |
| PNG 縦横 1/2 要求 | 32.51 ms | 89.72 ms | 32.28 MiB |
| WebP 2048² 原寸 | 75.12 ms | 298.49 ms | 16 MiB |
| WebP 縦横 1/2 | 73.85 ms | 293.39 ms | 4 MiB |
| ZIP ReadAll | 1.77 ms | 13.43 ms | 16.27 MiB |
| ZIP サイズ指定 | 0.92 ms | 11.21 ms | 8.00 MiB |
| 4096² NRGBA → RGBA | 69.73 ms | 117.13 ms | 64 MiB |
| 4096² NRGBA64 → RGBA | 82.73 ms | 201.21 ms | 64 MiB |
| 4096² RGBA コピー対照 | 8.63 ms | 5.60 ms | 64 MiB |

WebP は bench_test.go の syntheticImage と同じ RGBA パターンを libwebp 1.3.2 の WebPEncodeRGBA（品質 90）で符号化し、同一データを一時的な Go テストに埋め込んだ。decodeNative を呼び、原寸と縮小時の両辺を毎回検査した。符号化時間は含まない。追加ベンチは一時ファイルのため、既存の make ターゲットだけではこの WebP 行は再現されない。

ARM64 では JPEG 縮小で約 31% 短縮した。WebP は両機で Go の出力割当を約 75% 減らせるが、時間差は 2% 未満で測定のばらつきと同程度。原寸 WebP の先読みが始まった直後に別ページへ飛ぶ場合、現行の単一ワーカーではデコードだけで約 0.3 秒分の仕事が残り得る。表示要求の優先制御を描画移植より先に試す根拠になる。ARM64 の NRGBA 変換は 90–196 ms と変動が大きく、再測定時は電源状態とウォームアップを揃える。

### 残る実機評価

GUI テスト実行、GPU 転送・常駐量の実測、巨大 JXL の全展開は未実施。以降の Windows 実機評価は次の順で行う。

1. 現行版、改善版、Direct2D 試作で同一の入力列を使う。JPEG、WebP、透過 PNG、JXL、ZIP/RAR/7z、境界寸法、4K 画面、100/150/200% DPI を含める。まず内蔵 GPU と単体 GPU を分け、コールド起動と温まった状態も分ける。
2. エクスプローラー起動、連続 30 ページ、逆送り、遠距離ジャンプ、100% 拡大、モニター間移動、静止 60 秒、非アクティブと最小化からの再オープンを記録する。入力から最初の実画像、十分な解像度、実際の提示までの p50/p95、最大フレーム時間、Private Bytes、Go heap、専用・共有 GPU メモリ、待機 CPU、破棄されたデコード量を比較する。
3. 現行の load_timing は通常ファイルの read_ms が 0、decode_ms に I/O 込み、キュー待ちを含まない。debugMode の ReadMemStats も影響する。詳細ログの有無を分け、Windows 側の ETW/WPA 等で提示と待ちを照合する。make bench-decode-windows は WSL と Windows 連携がある環境でのデコード比較に使う。
4. 判断基準の例として、改善済み Ebitengine 比で初回表示 p95 を 25% 以上短縮、または GPU ピークを 30% 以上削減し、画質・操作・待機電力に重大な後退がない場合に Windows 版の本移植を検討する。数値は提案であり、測定結果や必須要件ではない。ディスクやデコードが支配的なら描画移植は保留する。

<details>
<summary>ZIP と変換の再現用 Go ベンチマーク</summary>

以下を一時ファイル nv_alloc_audit_test.go に保存し、Go 1.26 で go test nv_alloc_audit_test.go -bench . -benchmem -benchtime=5x -count=3 を実行する。固定した合成データ専用。実ファイル向けの上限処理は含まない。

```go
package audit

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"io"
	"testing"
)

var sink []byte

func BenchmarkZip(b *testing.B) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.CreateHeader(&zip.FileHeader{Name: "a.jpg", Method: zip.Store})
	w.Write(make([]byte, 8<<20))
	z.Close()
	r, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	f := r.File[0]
	for _, name := range []string{"ReadAll", "Sized"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				rc, err := f.Open()
				if err != nil {
					b.Fatal(err)
				}
				if name == "ReadAll" {
					sink, err = io.ReadAll(rc)
				} else {
					sink = make([]byte, f.UncompressedSize64)
					_, err = io.ReadFull(rc, sink)
					if err == nil {
						var tmp [1]byte
						n, e := rc.Read(tmp[:])
						if n != 0 || e != io.EOF {
							b.Fatal(e)
						}
					}
				}
				if err != nil {
					b.Fatal(err)
				}
				rc.Close()
			}
		})
	}
}
func BenchmarkConvert(b *testing.B) {
	rect := image.Rect(0, 0, 4096, 4096)
	for _, src := range []image.Image{image.NewNRGBA(rect), image.NewNRGBA64(rect), image.NewRGBA(rect)} {
		b.Run(fmt.Sprintf("%T", src), func(b *testing.B) {
			for b.Loop() {
				dst := image.NewRGBA(rect)
				draw.Draw(dst, rect, src, image.Point{}, draw.Src)
				sink = dst.Pix
			}
		})
	}
}

```

</details>
