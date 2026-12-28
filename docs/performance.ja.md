# NV の性能と画質を確かめる

[使い方](../README.md) · [ビルドとテスト](build.md) · [設計](architecture.md)

Windows で Win32 と Direct2D を採用した決め手は、ページ送りの応答、静止時の CPU 負荷、
描画資源を解放するタイミングを制御できることだった。起動時間にはばらつきがあり、
短時間の閲覧では Ebitengine 版のほうがワーキングセットが小さい場合もある。

以下は 2026 年 12 月の測定記録。特記のない測定は Windows x64、Ryzen 9 7950X3D、
Go 1.26.9、MinGW-w64、`native_decode`。同じ入力、表示サイズ、DPI、キャッシュ条件で
比較する。数値は回帰テストの合否基準には使っていない。

## ページ送りと静止時の負荷

[実画面のテスト](../testdata/viewperf)で、キー送信からウィンドウ中央に目的のページの
色が現れるまでを測った。ディスプレイの走査完了までの時間は含まない。

- `6ab1903` の両版で 2048×2048 の JPEG 31 枚を ZIP Store から表示。
  クライアントは 1080×750 物理画素、144 DPI。Ebitengine は DirectX を使用。
- 1 ページ表示するたびに 50 ms 待ち、30 ページずつ往復。起動順を交互に変えて
  各条件 4 回。全 960 回で正しいページを確認した。
- 表は各 120 標本の中央値と 95 パーセンタイル。単位は ms。

| 先読み | 方向 | Win32 中央値 | Win32 p95 | Ebitengine 中央値 | Ebitengine p95 |
|---|---|---:|---:|---:|---:|
| 有効 | 順 | 7.86 | 8.79 | 16.89 | 25.19 |
| 有効 | 逆 | 7.89 | 8.87 | 17.02 | 25.25 |
| 無効 | 順 | 25.83 | 33.08 | 57.79 | 58.88 |
| 無効 | 逆 | 16.60 | 32.98 | 33.85 | 58.49 |

先読み無効の復路を前半と後半に分けると、Win32 の中央値は 7.83 ms と 28.77 ms。
キャッシュに残る範囲を過ぎると再デコードが必要になる。両版ではキャッシュ内容も
イベント処理も違うので、描画 API 単体の差はこの測定からは分からない。

| 先読み有効の 4 試行 | Win32 | Ebitengine |
|---|---:|---:|
| 起動から初回表示 | 284.88–872.21 ms | 743.67–807.14 ms |
| 静止 1 秒間の CPU 時間 | 0.00 ms | 15.62–62.50 ms |
| 同区間の CPU サイクル | 237–267 万 | 5066–6297 万 |
| 31 枚目のワーキングセット | 257.74–302.70 MiB | 133.05–188.07 MiB |

0.00 ms は計測の粒度による。消費電力やバッテリー駆動時間は測っていない。

## コピーとメモリの内訳

### 画素変換と連続表示

[BenchmarkPreparePixels](../internal/viewer/pixels_test.go) で 2048×2048 の画像を
新しい RGBA に変換した場合と、所有権を移して同じバッファで変換した場合を比較した
（`facbc1b`）。追加の割り当ては 1 枚あたり 16,777,280 B から 64 B に減った。
不透明な NRGBA は 12.86 → 1.74 ms、アルファが変化する場合は 13.05 → 12.59 ms。
16 ビット入力を詰め直すときも元のバッファ容量は残る。

[連続表示テスト](../cmd/nvwin/soak_windows_test.go)では、同じ 2048×2048 の JPEG を
41 件格納した ZIP を 125 往復し、10 回に 1 回は等倍に切り替えた。Win32 ではパンと
設定・操作一覧の開閉も行った。960 回目から 10,000 回目まで、同じ往復位置で取った
20 標本の範囲を示す。描画条件が異なるため、ここでは資源の推移を見る。

| 指標（MiB） | Win32 | Ebitengine |
|---|---:|---:|
| Go HeapAlloc | 99.27–103.28 | 78.36–102.49 |
| ワーキングセット | 268.92–271.55 | 276.85–324.81 |
| PrivateUsage | 360.52–363.50 | 412.49–475.35 |
| DXGI ローカル | 47.28 | 113.71–113.96 |

両版ともキャッシュ表示は 16 枚、88 MiB。Win32 は Go の画素容量、Ebitengine は
基底テクスチャの推定量を数える。各指標には重複があるので合算しない。
Win32 は終了処理後に書庫をリネームでき、DXGI の両区分とも 0 MiB に戻った。

### 10944×10944 の JPEG XL

約 7.1 MiB の入力が RGBA8 では約 457 MiB になる。
[デコーダー単体](../internal/imgdecode/jxl_memory_windows_test.go)では毎回別プロセスを使い、
3 回の中央値を取った。原寸読み込みのピークワーキングセットは Go 版
（`d65857f`）で 6175 MiB、libjxl（`c39401f`）で 892 MiB。
libjxl で 1368×1368 に縮小出力すると 453 MiB だった。

[実ウィンドウ](../cmd/nvwin/large_windows_test.go)では同じ画像を 1078×744 にフィットさせてから
等倍に切り替えた。表は `c190691` で各方式を別プロセスで 1 回ずつ確認した値。

| 指標（MiB） | 部分転送 | 全面転送 |
|---|---:|---:|
| 等倍時の Go ヒープ | 471.85 | 14.95 |
| 等倍時の DXGI ローカル | 35.03 | 486.09 |
| 端へ移動後の DXGI ローカル | 40.71 | 486.09 |
| ピークワーキングセット | 946.35 | 943.83 |

部分転送は元の画素を RAM に残して GPU に送る範囲を絞る。
原寸を復元する際のピークはどちらも約 945 MiB だった。

### 書庫を逆順に読むとき

[TestArchiveTraversal](../internal/collection/traversal_windows_test.go) で
1024×1024 の異なる JPEG 32 枚（計 19.33 MiB）を読み出した。
`349a5d0` に同じ計測処理を加えた版と `5ecf29c` を比較した。
各方向で新しいキャッシュを使用し、3 回の中央値を取った。時間は `BorrowImage` の合計で、
一覧作成、CRC32 の照合、デコード、描画を除く。割り当ては Go の `TotalAlloc` の差分。

| 書庫と方向 | 読み出し時間の変化（ms） | 累積割り当ての変化（MiB） |
|---|---:|---:|
| ソリッド 7z 逆順 | 1875.47 → 365.99 | 471.31 → 129.56 |
| ソリッド RAR5 逆順 | 4342.02 → 824.96 | 266.91 → 59.20 |
| ZIP Store 順方向 | 5.14 → 3.67 | 12.19 → 1.31 |

ソリッド書庫では直前の展開で通過した画像を最大 8 枚、入力バッファの 8 MiB 枠内で
再利用する。末尾への初回ジャンプには効かない。ZIP では入力バッファを拡張するときに
余裕を持たせ、ファイルサイズが少しずつ増える場合の再確保を減らした。

## 縮小画質と実機表示

- **JPEG の段階**　デコードで縞が生じると、描画側で抑えるのは難しい。
  品質 92 の斜めの網点を 10 倍率、3 周波数で縮小した。緑成分の標準偏差を
  30 条件で平均すると、`-fast-jpeg` から標準に切り替えたとき、画素中心の 1 点で
  生成した原稿は 16.65 → 12.74、画素内 8×8 点を平均した原稿は 5.64 → 1.36。
  原稿と倍率の組み合わせによっては干渉が強まる場合もある。
- **描画の段階**　標準ではデコード済みの画像に対して 61% 以上、等倍未満で
  単一ビットマップに畳み込みを適用する。分割画像やエフェクト非対応の機器では
  組み込みフィルターを使う。`A` は描画側の切り替えに使える。
- **異なる DPI**　x64 で 96 DPI と 144 DPI の実モニターを 3 往復し、移動直後の
  画像と余白を 24 点で照合した。`d168cd5` の全面再描画により、拡大方向の一致数は
  6 点から 24 点になった。縮小方向は前後とも 24 点。画像の再転送は発生しなかった。
- **ARM64**　Snapdragon X Plus 実機の利用報告では、内蔵 GPU とリモートデスクトップの
  両方で画像、操作一覧、設定が正常に表示された。
  SSH 経由の合成画像の検査にはソフトウェア描画の WARP を使った。
  ARM64 の実 GPU での応答時間は未測定。

## 追試手順

[Windows x64 のビルド環境](build.md#windows)を用意し、WSL2 から
リポジトリのルートで実行する。最初に測定用の EXE を作り、以降は同じシェルで
必要な試験だけを選ぶ。`$work` に測定用の EXE と生成した書庫が残る。

```sh
make windows windows-ebiten
work=$(mktemp -d)
(
  export GOOS=windows GOARCH=amd64 CGO_ENABLED=1
  export CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++
  go test -tags native_decode -c -o "$work/timing.exe" ./testdata/viewperf
  go test -tags native_decode -c -o "$work/scaling.exe" ./cmd/nvwin/testdata/scaling
  go test -tags native_decode -c -o "$work/direct.exe" ./cmd/nvwin
  go test -tags 'native_decode soak' -c -o "$work/ebiten.exe" .
  go test -tags native_decode -c -o "$work/collection.exe" ./internal/collection
)
```

### 実画面の応答と復帰

Windows デスクトップで両版のウィンドウ中央が見えるようにする。
`covered` が増えて `sampled 0` になる場合は、画面中央を覆うウィンドウを移動して再実行する。
`-regular` は Ebitengine 版、`-preview` は Win32 版を指定する引数。
短い動作確認には `-pages=4 -trials=1` を使える。

```sh
for preload in true false; do
  "$work/timing.exe" -test.run '^TestWindowTiming$' -test.v -test.timeout=5m \
    -regular ./nv-ebiten.exe -preview ./nv.exe -pages=31 -turns=1 \
    -gap=50ms -idle=1s -trials=4 -check-restore -preload="$preload"
done
```

### 画質と連続表示

最初のループで実機と WARP の描画結果を調べる。続く 2 コマンドは各 1 万回の
連続表示で、短縮する場合は `-soak-turns=1` で 80 回になる。

```sh
for warp in false true; do
  "$work/scaling.exe" -test.v -warp="$warp" \
    -test.run '^Test(OverlayPixels|Region|FlipPixels|Resample|Harmonics|Halftone)$'
done
"$work/direct.exe" -test.run '^TestWindowSoak$' -test.v -soak-turns=125 -test.timeout=45m
EBITENGINE_GRAPHICS_LIBRARY=directx "$work/ebiten.exe" \
  -test.run '^TestWindowSoak$' -test.v -soak-turns=125 -test.timeout=45m
```

### 大きな画像の部分転送

ローカルに `test_images/jpegxltest.jxl` がある場合のみ実行する。

```sh
(
  cd cmd/nvwin || exit
  export NV_TEST_LARGE_JXL=1 WSLENV=NV_TEST_LARGE_JXL${WSLENV:+:$WSLENV}
  for partial in true false; do
    "$work/direct.exe" -test.run '^TestLargeWindow$' -test.v -partial-upload="$partial"
  done
)
```

### 書庫の読み出し

`7z` を使って合成画像から書庫を作る。RAR5 も比較する場合は同じ JPEG を
`Rar.exe a -cfg- -s -m1 -md8m -ma5 -idq ../book.rar *.jpg` で固め、
下のループに `book.rar` を追加する。

```sh
go run ./testdata/archivepages "$work/pages"
(
  cd "$work/pages" || exit
  7z a -t7z -m0=lzma2 -ms=on -md=8m -mmt=1 ../book.7z *.jpg
  7z a -tzip -mx=0 ../book.zip *.jpg
)
(
  cd "$work" || exit
  for book in book.7z book.zip; do
    ./collection.exe -test.run '^TestArchiveTraversal$' -test.v \
      -test.count=3 -test.timeout=4m -archive-trial="$book"
  done
)
```
