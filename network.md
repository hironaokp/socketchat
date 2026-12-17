# ゼロから理解するネットワークとソケット通信
## Linux で一歩ずつ観察するハンズオン（第2版）

この教材は、ネットワークの用語を知っていることを前提にしない。コマンドを暗記することが目的でもない。

最終的な目標は、C 言語で次のように書いたとき、何がカーネルに依頼され、どのようなデータがどこを通って相手のプロセスに届くのかを、自分の言葉で説明できることだ。

~~~c
int fd = socket(AF_INET, SOCK_STREAM, 0);
/* 相手との接続を確立する */
send(fd, "A", 1, 0);
~~~

## この教材の読み進め方

各実習は、次の順番で進める。

1. **疑問**：なぜこれが必要なのか？
2. **仕組み**：実体は物理装置なのか、カーネル内のデータ構造なのか？
3. **操作**：何をするコマンドなのか？ 引数には何を指定しているのか？
4. **観察**：何が変わったのか？ まだ何も変わっていないものは何か？
5. **確認**：自分で説明できるか？

動作を確認できなかった場合は前に進まない。後の章で使う配置を段階的に作るので、実習環境は最後の後片付けまで残す。各章を一日ずつ進めてもよい。続きから再開する場合は、既に作成したデバイスを再作成せず、先に一覧を確認する。

---

## 目次

- 準備：何を実験するのか
- 第1章：NIC、インターフェース、Ethernet
- 第2章：名前空間とは何か
- 第3章：veth の二つの端を接続する
- 第4章：MAC アドレスと Ethernet フレーム
- 第5章：スイッチ、bridge、FDB
- 第6章：IPv4 アドレスを割り当てる
- 第7章：ARP、FDB、ルーティングテーブルを区別する
- 第8章：二つのネットワークの間にルーターを作る
- 第9章：パケットの中身を両側で比較する
- 第10章：TCP とポート番号
- 第11章：ソケットとはカーネルの何なのか
- 第12章：C 言語で一文字を送信する
- 第13章：ネットワーク越しの受信、Tailscale
- 第14章：チャットサーバーへの道
- 付録：後片付け、問題が起きたとき、用語集、参考資料

---

# 準備：何を実験するのか

## P-1. 実習環境

普通の Linux PC または Raspberry Pi OS を想定する。Ubuntu/Debian 系の例を使用する。Windows なら WSL2 または Linux VM でも試せるが、カーネル・権限・WSL の構成によって仮想ネットワーク機能に制限がある。WSL1 では今回の Linux カーネルを利用した実験は想定しない。

不足しているコマンドがある場合だけインストールする。

~~~bash
sudo apt update
sudo apt install iproute2 iputils-ping tcpdump python3 build-essential strace netcat-openbsd
~~~

| コマンド | 何を観察・操作できるか |
|---|---|
| `ip` | ネットワークインターフェース、名前空間、IP、経路、近隣情報 |
| `bridge` | Ethernet スイッチ（Linux bridge）の転送情報 |
| `tcpdump` | 送受信されるデータのヘッダやバイト列 |
| `ping` | ICMP による相手との到達確認 |
| `nc` | TCP 接続を操作するための簡易クライアント・サーバー |
| `ss` | カーネルが持つソケット |
| `strace` | プログラムが発行するシステムコール |
| `cc` | C プログラムのコンパイル |

`sudo` は管理者権限でコマンドを実行するためのもの。ネットワークの作成や生のフレーム送信には管理権限が必要になる。本当に管理権限が必要な部分だけで使っている。

## P-2. 普段のネットワークを壊さないための方針

今回、普段の LAN ケーブル、Wi-Fi、既存のルーター、SSH に関する設定は触らない。名前空間と仮想デバイスを作成し、その内側だけで実験する。

第1版の `sklab-a`、`sklab-c` などと衝突しないように、第2版では名前に `sklab2-` を付ける。`sk` は socket、`lab` は laboratory の略として付けた教材独自の名前。Linux の特別な予約語ではない。

実習開始前の確認：

~~~bash
sudo ip netns list
ip -br link
~~~

`sklab2-` で始まる名前が既に存在する場合は、新しく作成する前に由来を確認する。既存の他人のデバイスや、用途不明のデバイスは消さない。途中でコマンドが失敗した場合は、原因を調べてから続ける。

## P-3. 実験の完成形（初めは読まなくてもよい）

マシンの代わりに名前空間 a, b, c, d, r を使い、スイッチを置くための名前空間 sw を別に作る。a と b だけを直接接続するところから始める。最終的には以下の構成になる。

~~~text
     a                  b                  c
192.168.10.10      192.168.10.20      192.168.10.30
     |                  |                  |
     +--------------- [ sw ] --------------+
                        |
                      eth0
                   192.168.10.1
                       [ r ]           ルーター
                   192.168.20.1
                      eth1
                        |
                        d
                   192.168.20.10
~~~

全て仮想 Ethernet であり、実際のコンピュータ一台の中に作成する。物理 LAN を接続したり、IP を変更したりする必要はない。第8章までこの図のすべてを理解しなくてもよい。

---

# 第1章：NIC、インターフェース、Ethernet

## 1-1. まず何が物理的に存在するのか

物理的な Ethernet の場合、必要なのは二つの信号送受信用装置と伝送媒体である。

~~~text
 CPU / RAM         NIC        LAN cable        NIC       CPU / RAM
+---------+    +--------+   ============    +--------+   +---------+
|  PC A   |----|  PHY   |===================|  PHY   |---|   PC B  |
+---------+    +--------+                    +--------+   +---------+
~~~

NIC（Network Interface Controller/Card）：通信のためのハードウェア。実際には PHY（物理層を担う部分）などが電気信号を送受信する。光ファイバーや無線なら伝送方式は異なる。

しかし、電気信号だけでは「1ビットの境界はどこか」「何が宛先か」などの約束がない。Ethernet にはそうした通信に必要な規格が定められている。

**Ethernet が TCP/IP そのものというわけではない。** Ethernet を使って別のプロトコルのデータを運ぶこともできる。

## 1-2. ネットワークインターフェースとは何か

OS は、NIC の制御操作をユーザープログラムへそのまま公開するのではなく、ネットワークインターフェースという論理的な対象を管理する。

~~~text
ユーザープロセス
     |
     | 通信 API
     v
Linux カーネル
     |
     | ネットワークインターフェース（例: enp3s0）
     | デバイスドライバ
     v
物理 NIC
~~~

仮想インターフェースの場合、下に物理デバイスが直接存在しないこともある。veth、loopback、bridge などがその例。

Linux カーネル内ではネットワークデバイスを表す `struct net_device` などのオブジェクトが管理されている。詳細な構造体を今覚える必要はない。

## 1-3. まず自分の PC のネットワークデバイスを見てみる

~~~bash
ip link show
~~~

コマンドを分解する。

| 部分 | 意味 |
|---|---|
| ip | iproute2 に含まれるネットワーク設定・表示コマンド |
| link | ネットワークデバイスを操作対象にする |
| show | 内容を表示する（設定変更は行わない） |

`link` はここでは Ethernet ケーブルだけを意味しない。`ip link` では、物理的・仮想的なネットワークデバイスの情報を扱う。

出力例（実機によって異なる）：

~~~text
1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 ...
    link/loopback 00:00:00:00:00:00 ...
2: enp3s0: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 ...
    link/ether 12:34:56:78:9a:bc brd ff:ff:ff:ff:ff:ff
~~~

- `1:`、`2:`：カーネルが管理するインターフェース番号（ifindex）。名前空間の中で識別する。
- `lo`：loopback。自分自身との通信に使う仮想インターフェース。
- `enp3s0`：ある物理デバイスの Linux での名前の例。環境により eth0、ens33、wlan0 などになる。
- `UP`：管理上、使用するために有効化されていること。
- `LOWER_UP`：下位リンクが使用可能であることの表示。仮想デバイスも同じような状態を持つ。
- `mtu`：そのインターフェースで扱うネットワーク層パケットのサイズに関係する設定。通常の Ethernet では1500バイトがよくある。
- `link/ether`：Ethernet 型インターフェースであること。
- `12:34:56:78:9a:bc`：MAC アドレスの例。
- `brd`：ブロードキャスト用アドレス。

短く表示するなら次のコマンド。

~~~bash
ip -br link
~~~

`-br` は brief（簡潔な表示）の略。表示形式の違いだけで、デバイスを変更しない。

## 1-4. link と addr は何が違うか

~~~bash
ip -br addr
~~~

`addr` は address（アドレス）。インターフェースに設定された IP アドレスを表示・管理する。

| 操作 | 扱う対象 |
|---|---|
| `ip link` | ネットワークデバイスそのもの、MAC、状態など |
| `ip addr` | そのデバイスに設定する IP アドレス |
| `ip route` | IP パケットをどこへ送るかという経路 |
| `ip netns` | これらの管理対象を分離するネットワーク名前空間 |

IP アドレスを設定していなくても Ethernet インターフェースは存在できる。逆に、何も存在しないインターフェース名に IP アドレスを設定することはできない。

**ここまでの確認**

Q. `ip link show` は IP 通信を開始するのか？  
A. いいえ。カーネル内のデバイス情報を表示するだけ。

Q. Ethernet インターフェースは必ず物理 NIC なのか？  
A. いいえ。物理 NIC に対応するものも、純粋にソフトウェアで動作するものもある。

---

# 第2章：名前空間とは何か

## 2-1. なぜ実際の PC を二台用意しなくてよいのか

通常一台の Linux PC は、一組のネットワーク設定を共有している。これを複数の論理的な管理領域に分けたものが Network Namespace（ネットワーク名前空間）だ。

~~~text
一つの Linux カーネル
├── 初期のネットワーク名前空間（普通の PC のネットワーク設定）
│   ├── 通常の NIC
│   ├── IP アドレス
│   ├── ルーティング情報
│   └── ソケット
├── 名前空間 a
│   ├── 独自のネットワークデバイス
│   ├── 独自の IP 設定
│   ├── 独自の経路
│   └── 独自のソケット
└── 名前空間 b
    └── 同様に独立
~~~

実体はカーネルの管理情報（Linux では `struct net` など）であり、別の CPU や別の OS を起動しているのではない。一つのカーネル内で、ネットワークに関する資源を分離する仕組み。

名前空間を切り替えることは、プロセスから見えるネットワーク環境を切り替えることになる。ファイルシステム全体や PID 空間を自動的に隔離するわけではない。

物理 NIC は同時に一つのネットワーク名前空間に所属する。インターフェース名は名前空間ごとに管理されるため、a と b それぞれに eth0 という同名の別デバイスを持たせられる。

## 2-2. まず一つだけ作る

~~~bash
sudo ip netns add sklab2-a
~~~

分解：

| 部分 | 意味 |
|---|---|
| ip netns | ネットワーク名前空間を操作する |
| add | 新しい名前空間を作る |
| sklab2-a | 管理用に付けた名前 |

`a` に技術的な意味はない。今回は最初から a、b、後から c、d を登場させる。

この操作の直後：

- カーネルに独立したネットワーク管理領域ができる。
- 通常は専用の loopback デバイス（lo）が用意される。
- 外部ネットワークへの仮想ケーブルや NIC はまだない。
- 名前空間内で新しい OS やアプリケーションは起動していない。

観察：

~~~bash
sudo ip netns list
sudo ip -n sklab2-a link show
~~~

予想される最初の状態：

~~~text
sklab2-a

1: lo: <LOOPBACK> mtu 65536 ... state DOWN ...
~~~

`ip -n 名前空間` は、ip コマンドが指定したネットワーク名前空間の資源を操作するオプション。`-n` の後に名前空間名を書く。

## 2-3. -n と netns exec は何が違うのか

次の二つは、今回の ip の表示操作では同じネットワーク環境を対象にする。

~~~bash
sudo ip -n sklab2-a link show
sudo ip netns exec sklab2-a ip link show
~~~

ただし、`ip netns exec 名前空間 コマンド` は ip 以外のコマンドもその名前空間で実行できる。

~~~bash
sudo ip netns exec sklab2-a readlink /proc/self/ns/net
readlink /proc/self/ns/net
~~~

たとえば、次のように異なる番号が出る。

~~~text
net:[402653....]
net:[402653....]
~~~

同じ Linux であってもプロセスが所属するネットワーク名前空間が異なることが分かる。

ここでファイルやディレクトリ全体が別の PC になったわけではない。後で通常のシェルでコンパイルした C プログラムを、namespace 内で実行できるのはそのため。

## 2-4. 二つ目を作る

~~~bash
sudo ip netns add sklab2-b

sudo ip -n sklab2-a -br link
sudo ip -n sklab2-b -br link
~~~

図：

~~~text
名前空間 a         名前空間 b
+---------+        +---------+
|   lo    |        |   lo    |
+---------+        +---------+
    まだ接続されていない
~~~

名前空間を二つ作っても、それだけでは互いに通信できない。ネットワークデバイスの管理領域を作っただけだからだ。

**ここまでの確認**

Q. namespace は LAN ケーブルなのか？  
A. いいえ。カーネル内のネットワーク管理領域。

Q. 新しい名前空間に外部への Ethernet デバイスは存在するか？  
A. 通常の作成直後は存在しない。

Q. 何を追加すれば両者を接続できるか？  
A. 二つの端を持つ仮想ネットワークデバイス。次章で作る veth である。

---

# 第3章：veth の二つの端を接続する

## 3-1. veth とは何か

Virtual Ethernet の略称として使われる Linux のデバイス種別。veth は必ずペアになっている。一方から送出された Ethernet データを、もう一方が受信するようになっている。

~~~text
   veth の一端                 veth のもう一端
+---------------+          +---------------+
| endpoint A    |==========| endpoint B    |
+---------------+   仮想   +---------------+
                 Ethernet
~~~

それぞれがカーネル内のネットワークデバイス。veth は「ケーブルそのもの」というより、仮想的に直結された二つの Ethernet デバイスを一度に提供する仕組み。

まずは a と b を直接つなぐ。スイッチはまだ作らない。

## 3-2. veth ペアを作る

通常のターミナルで次を実行する。

~~~bash
sudo ip link add sklab2-va type veth peer name sklab2-vb
~~~

| 部分 | 意味 |
|---|---|
| ip link add | 新しいネットワークデバイスを用意する |
| sklab2-va | 一端の名前 |
| type veth | デバイスの種類は veth |
| peer name sklab2-vb | もう一端の名前も決める |

このコマンド一行で二つの端が作られる。

~~~bash
ip -br link
~~~

この時点ではまだ両方とも通常の名前空間にある。a や b の中に置かれていない。

## 3-3. 一端ずつ移動する

~~~bash
sudo ip link set sklab2-va netns sklab2-a
sudo ip link set sklab2-vb netns sklab2-b
~~~

`link set` は既存のデバイスの設定変更。`netns 名前` を指定すると、そのデバイスが所属するネットワーク名前空間を移動する。ペアとしての関係は残る。

~~~bash
ip -br link
sudo ip -n sklab2-a -br link
sudo ip -n sklab2-b -br link
~~~

普段の名前空間から二つの veth が見えなくなっても、消えたわけではない。所属先が変わった。

## 3-4. 各端の名前を eth0 にする

~~~bash
sudo ip -n sklab2-a link set sklab2-va name eth0
sudo ip -n sklab2-b link set sklab2-vb name eth0
~~~

`name eth0` はデバイスの名前を変更するだけ。新しいデバイスを作る操作ではない。

名前空間ごとに名称を分離しているので、同じ eth0 を二つ持てる。

~~~text
sklab2-a                  sklab2-b
+--------+                +--------+
| eth0   |================| eth0   |
+--------+                +--------+
~~~

## 3-5. 分かりやすい MAC アドレスを指定する

実際には veth 作成時に MAC アドレスが自動的に設定される。実験結果を読みやすくするために、実習専用の値を指定する。

~~~bash
sudo ip -n sklab2-a link set eth0 address 02:00:00:00:00:0a
sudo ip -n sklab2-b link set eth0 address 02:00:00:00:00:0b
~~~

ここでの `address` は MAC アドレス。`ip addr add ...` とは別の操作。

02 で始まる今回の値はローカル管理のユニキャスト MAC として選んでいる。他のネットワークには送らない。

## 3-6. インターフェースを有効化する

~~~bash
sudo ip -n sklab2-a link set lo up
sudo ip -n sklab2-a link set eth0 up

sudo ip -n sklab2-b link set lo up
sudo ip -n sklab2-b link set eth0 up
~~~

`up` は管理上使用可能にする指定。IP アドレスの設定や TCP の接続ではない。veth では互いの端が使用可能かどうかもリンク状態に影響する。

~~~bash
sudo ip -n sklab2-a link show
sudo ip -n sklab2-a -4 addr show dev eth0
~~~

`-4` は IPv4 だけを対象にする指定。`dev eth0` は指定のデバイスだけを見るという意味。

まだ IPv4 アドレスは設定していないので、inet という IPv4 アドレス表示はないはず。IPv6 リンクローカルアドレスが自動で生成される環境もあるが、この実習の IPv4 通信とは別である。

## 3-7. ip コマンドはカーネルにどう指示しているのか（補足）

通常、ip コマンド自身が veth の中をデータが移動する仕組みを実装しているわけではない。iproute2 は Netlink（Linux のカーネルとユーザー空間の間の通信機構）を使い、カーネルにデバイスの作成・削除・設定変更などを依頼する。

例えば ip link add はカーネルに仮想デバイスの作成を要求し、カーネルの veth 実装が両端を作成する。ip コマンドのプロセスが終了してもデバイスが残るのは、そのオブジェクトを保持・管理しているのがカーネルだから。

同じ意味で ip netns add は、名前空間を維持できるよう作成・登録する操作であり、コマンドを実行したままにしておく必要はない。

これは実際に Ethernet フレームを送るデータ通信とは別の、管理情報のやり取りである。

**ここまでの確認**

Q. veth を作った時に IP アドレスは必須だったか？  
A. いいえ。Ethernet レベルの接続を用意しただけ。

Q. a と b に同じ名前の eth0 があるのはどうしてか？  
A. 名前空間ごとにネットワークデバイスの管理範囲が異なるため。

Q. もう IP の ping は通るか？  
A. まだ IPv4 アドレスや経路が設定されていないので、IPv4 の宛先を指定する ping はこのままでは使用できない。ただし次章では Ethernet 自体の送信ができることを確かめる。

---

# 第4章：MAC アドレスと Ethernet フレーム

## 4-1. MAC アドレスは実体として何か

通常の Ethernet MAC アドレスは48ビット（6バイト）の値。

例：a の MAC アドレス

~~~text
02:00:00:00:00:0a
~~~

各値は16進数2桁で1バイトを表す。6バイトなので全48ビット。

実体は物理的な部品番号ではなく、NIC や OS が管理し、Ethernet フレームに含めるアドレス情報。物理 NIC に工場出荷時のアドレスが記録されていることはあるが、実験した通り、ソフトウェアによる変更や仮想インターフェースへの割り当ても可能。

MAC は Media Access Control の略。ネットワークインターフェースの MAC 値と Ethernet フレーム内の送信元・宛先 MAC 値は別の場所に存在し、送信時に通常は適切な値をヘッダに設定する。

## 4-2. Ethernet フレームとは何か

a から b に HELLO と送る場合、単に HELLO だけではなく、宛先などの情報を前に追加する。

~~~text
| Destination MAC | Source MAC | EtherType | Payload |
| 02:...:0b       | 02:...:0a   | 0x88b5    | HELLO  |
|      6 byte     |   6 byte   |  2 byte   | ...    |
~~~

ここでは VLAN タグなしの Ethernet II を考える。

- Destination MAC：同じ Ethernet の範囲での宛先。
- Source MAC：送信元。
- EtherType：ペイロードの種類を示す16ビットの値。IPv4 は 0x0800、ARP は 0x0806。
- Payload：運ぶデータ。通常の Ethernet フレームでは最低サイズに満たない場合はパディングが必要。
- 実際の物理 Ethernet には誤り検出用 FCS などもある。veth や一般のキャプチャでは物理層の同期信号・FCS の全てが観察されるわけではない。

## 4-3. IP を使わずに送信する

通常の ping は IPv4 または IPv6 を使うので、まだ使わない。

Linux には AF_PACKET というリンク層ソケットがある。これを使い、自分で Ethernet ヘッダを用意して送信してみる。

Python を使うのは、数行でバイト列を組み立てられて観察に集中できるため。後で TCP ソケットの C プログラムも書く。

まず、ホームディレクトリに実習用フォルダを作る。

~~~bash
mkdir -p ~/socket-lab2
cd ~/socket-lab2
~~~

次のファイルを `ether-send.py` として保存する。

~~~python
#!/usr/bin/env python3
import socket
import sys

if len(sys.argv) != 4:
    raise SystemExit("Usage: ether-send.py INTERFACE SRC_MAC DST_MAC")

interface, src_text, dst_text = sys.argv[1:]
src = bytes.fromhex(src_text.replace(":", ""))
dst = bytes.fromhex(dst_text.replace(":", ""))

if len(src) != 6 or len(dst) != 6:
    raise SystemExit("MAC addresses must contain 6 bytes")

ether_type = bytes.fromhex("88b5")
payload = b"HELLO AT L2".ljust(46, b"\x00")

frame = dst + src + ether_type + payload

with socket.socket(socket.AF_PACKET, socket.SOCK_RAW,
                   socket.htons(0x88b5)) as s:
    s.bind((interface, 0))
    print("Sent bytes:", s.send(frame))
~~~

何をしているのか：

| コード | 意味 |
|---|---|
| `bytes.fromhex(...)` | 16進数で書いた MAC アドレスを実際のバイト列にする |
| `ljust(46, b"\x00")` | ペイロードを46バイトまでゼロで埋める |
| `dst + src + ...` | Ethernet ヘッダとデータを順番に連結する |
| `AF_PACKET` | Linux のリンク層ソケット。IP の上の通信に限定しない |
| `SOCK_RAW` | 自分で用意したリンク層ヘッダを含むフレームを送れる種類 |
| `0x88b5` | ローカル実験目的で使う EtherType の一つ |
| `bind((interface, 0))` | このパケットソケットを指定インターフェースに関連付ける |
| `send(frame)` | フレームのバイト列をカーネルへ渡す |

この raw socket は専用の隔離ネットワークにだけ使用する。管理権限を要する。ここでは TCP や UDP は一切使っていない。

## 4-4. 受信側で先に観察を始める

**ターミナル1（b）**

~~~bash
sudo ip netns exec sklab2-b tcpdump -i eth0 -e -nn -XX \
    -c 1 'ether proto 0x88b5'
~~~

- `tcpdump`：フレーム・パケットをキャプチャする。
- `-i eth0`：対象のインターフェースを選択する。
- `-e`：リンク層ヘッダも表示。
- `-nn`：IP やポートなどを名前へ変換せず数値で表示。
- `-XX`：リンク層ヘッダを含めて16進数と文字列で表示。
- `-c 1`：条件に合うフレームを一つ観察したら終了。
- `ether proto 0x88b5`：実験用 EtherType だけを対象にするフィルタ。他のバックグラウンド通信は表示されない。

'listening on eth0' のような表示が出て待機する。受信はまだしていない。

## 4-5. 今度は送る

**ターミナル2（a）**

~~~bash
sudo ip netns exec sklab2-a \
    python3 "$HOME/socket-lab2/ether-send.py" \
    eth0 02:00:00:00:00:0a 02:00:00:00:00:0b
~~~

送信側の期待する表示：

~~~text
Sent bytes: 60
~~~

受信側の概略：

~~~text
02:00:00:00:00:0a > 02:00:00:00:00:0b,
ethertype Unknown (0x88b5), length 60:
    0x0000:  0200 0000 000b 0200 0000 000a 88b5 4845
    0x0010:  4c4c 4f20 4154 204c 3200 ...
~~~

環境によって表示形式は異なる。

先頭6バイトは宛先 MAC、次の6バイトは送信元 MAC、続く 88 b5 は EtherType。48 45 4c 4c 4f は ASCII の HELLO。

FCS が送信のためのこの60バイトに含まれていないのは、ここでは veth のフレームを使っており、物理伝送用の FCS をこのプログラムで構築していないため。

**観察できた事実**

- a や b に IPv4 アドレスがなくてもフレームは届いた。
- TCP のコネクションを作っていない。
- 実際の LAN ケーブルを使わず、カーネルの仮想デバイス上で通信した。
- IP や TCP がなくても Ethernet 自体のデータ転送が成立する。

もし tcpdump が終了しなければ、先にキャプチャを開始したか、インターフェースが UP か、MAC アドレスが合っているか確認する。Ctrl-C で待機を終了できる。

---

# 第5章：スイッチ、bridge、FDB

## 5-1. なぜスイッチが必要なのか

1本の Ethernet 接続なら a と b を直接つなげばよい。

3台目 c を加える場合、各PCに必要な数の NIC を持たせて全てのペアをケーブルで接続するのは面倒だ。一般的な LAN では各PCをスイッチにつなぎ、スイッチに転送を任せる。

~~~text
a ───────┐
b ───────┼── [Ethernet switch]
c ───────┘
~~~

Linux の bridge（network bridge）を使うと、Ethernet スイッチと同じ役割をソフトウェアで実現できる。bridge 自体はネットワークデバイスとして見えるが、今回のように IP を設定せず、リンク層のフレーム転送だけを担当させられる。

## 5-2. 直接接続をいったん外す

今までの a と b の Ethernet ケーブルに相当する veth を外す。

~~~bash
sudo ip -n sklab2-a link delete eth0
~~~

veth はペアになっているので、片方を削除するともう一方も削除される。

~~~bash
sudo ip -n sklab2-a -br link
sudo ip -n sklab2-b -br link
~~~

a と b の名前空間自体は残り、それぞれの lo が見えるはず。消したのは仮想 Ethernet デバイスであり、名前空間全体ではない。

## 5-3. スイッチ用の環境を作る

~~~bash
sudo ip netns add sklab2-sw
sudo ip -n sklab2-sw link add br0 type bridge
sudo ip -n sklab2-sw link set br0 up
~~~

- sw は switch の略として付けた名前空間名。
- br0 は bridge の名前。
- `type bridge` は Linux カーネルの bridge 型のネットワークデバイスを生成する指定。

~~~bash
sudo ip -n sklab2-sw link show
~~~

今の br0 にはまだどのPCも接続されていない。スイッチ本体だけを用意した状態である。

## 5-4. a からスイッチへの仮想ケーブルを作る

~~~bash
sudo ip link add sklab2-ha type veth peer name sklab2-sa
sudo ip link set sklab2-ha netns sklab2-a
sudo ip link set sklab2-sa netns sklab2-sw

sudo ip -n sklab2-a link set sklab2-ha name eth0
sudo ip -n sklab2-sw link set sklab2-sa name pa
~~~

ha は host A 側、sa は switch A 側。a 側を eth0、スイッチ側を pa（port A）に改名した。

ただし、pa はまだ br0 の転送機能に参加していない。次のコマンドがケーブルをスイッチの接続口につなぐことに相当する。

~~~bash
sudo ip -n sklab2-sw link set pa master br0
~~~

`master br0`：pa を br0 の配下（bridge port）へ追加する。別のケーブルを新規に作るのではなく、既にあるインターフェースの所属先を bridge に設定する。

~~~bash
sudo ip -n sklab2-a link set eth0 address 02:00:00:00:00:0a
sudo ip -n sklab2-a link set eth0 up
sudo ip -n sklab2-sw link set pa up
~~~

観察：

~~~bash
sudo ip -n sklab2-a -br link
sudo ip -n sklab2-sw link show
sudo ip netns exec sklab2-sw bridge link
~~~

~~~text
a: eth0 ========== pa ── br0 :sw
                   ↑
            bridge の一つの接続口
~~~

port という英語には文脈によって「接続口」のような意味がある。ここでの bridge port はインターフェース pa のこと。後で学ぶ TCP のポート番号5000とは無関係だ。

## 5-5. b も同じように接続する

次の各行で何をしているか、a の場合に対応させて考える。

~~~bash
sudo ip link add sklab2-hb type veth peer name sklab2-sb
sudo ip link set sklab2-hb netns sklab2-b
sudo ip link set sklab2-sb netns sklab2-sw

sudo ip -n sklab2-b link set sklab2-hb name eth0
sudo ip -n sklab2-sw link set sklab2-sb name pb
sudo ip -n sklab2-sw link set pb master br0

sudo ip -n sklab2-b link set eth0 address 02:00:00:00:00:0b
sudo ip -n sklab2-b link set eth0 up
sudo ip -n sklab2-sw link set pb up
~~~

## 5-6. c を追加する

~~~bash
sudo ip netns add sklab2-c

sudo ip link add sklab2-hc type veth peer name sklab2-sc
sudo ip link set sklab2-hc netns sklab2-c
sudo ip link set sklab2-sc netns sklab2-sw

sudo ip -n sklab2-c link set sklab2-hc name eth0
sudo ip -n sklab2-sw link set sklab2-sc name pc
sudo ip -n sklab2-sw link set pc master br0

sudo ip -n sklab2-c link set eth0 address 02:00:00:00:00:0c
sudo ip -n sklab2-c link set eth0 up
sudo ip -n sklab2-c link set lo up
sudo ip -n sklab2-sw link set pc up
~~~

完成形：

~~~text
a: eth0 ========== pa ┐
b: eth0 ========== pb ├── br0 :sw
c: eth0 ========== pc ┘
~~~

~~~bash
sudo ip netns exec sklab2-sw bridge link
sudo ip -n sklab2-sw -br addr
~~~

bridge 配下に pa、pb、pc があることを確認。各端が UP で、転送可能な状態になっていることも確認する。まだ IPv4 アドレスは不要である。

## 5-7. FDB とは何か、誰が設定するのか

FDB = Forwarding Database（転送データベース）。

スイッチが「この宛先 MAC に対するフレームは、どの接続口から出せばよいか」を調べるための管理表。今回は Linux カーネル内の bridge が FDB を管理する。通常は人間が全て手で登録するわけではない。

学習ルールを極端に簡略化すると次のようになる。

1. pa からフレームが届く。
2. フレームの送信元が MAC A なら、「A は pa の先にいる」と記録する。
3. 宛先 MAC が記録されていれば、その接続口へ送信する。
4. 記録されていなければ、原則として受信口以外の同じ LAN 内の有効な接続口へ送信する（unknown unicast flooding）。
5. 同じ送信元を別の接続口から学習すれば、対応が変わることがある。

宛先 MAC ではなく**送信元 MAC を見て学習する**点が重要。受信口と送信元の対応が分かるからである。

スイッチの FDB は MAC アドレスと VLAN などの情報も用いる場合があるが、ここでは一つの VLAN の単純な bridge として扱う。物理的なスイッチでは転送テーブルをハードウェア等が実装することもある。

## 5-8. FDB を観察する

~~~bash
sudo ip netns exec sklab2-sw bridge fdb show br br0
~~~

既に多数の MAC が表示される場合がある。bridge 自身のエントリ、自動生成の multicast 情報、IPv6 のバックグラウンド通信による学習などがあるため、「最初は完全に空」とは限らない。

ここでは自分で指定した MAC A/B/C の動的な学習エントリに注目する。

## 5-9. 知らない宛先へ送ったらどうなるか

意図的に、存在しない実習専用 MAC 宛へフレームを送り、スイッチの flooding を観察する。b と c の両方を見たいので端末を二つ用意する。

**ターミナル1（b）**

~~~bash
sudo ip netns exec sklab2-b tcpdump -i eth0 -e -nn -c 1 \
    'ether proto 0x88b5'
~~~

**ターミナル2（c）**

~~~bash
sudo ip netns exec sklab2-c tcpdump -i eth0 -e -nn -c 1 \
    'ether proto 0x88b5'
~~~

**ターミナル3（a）**

~~~bash
sudo ip netns exec sklab2-a \
    python3 "$HOME/socket-lab2/ether-send.py" \
    eth0 02:00:00:00:00:0a 02:00:00:00:00:fe
~~~

未学習の宛先 ...:fe のフレームは、普通の設定の bridge では次のように転送される。

~~~text
a → pa [br0] → pb → b
             └→ pc → c
~~~

b/c の tcpdump は通常プロミスキャスモード（自分宛てではないフレームも観察できる状態）で動作するため、そのフレームを見られる。これは通常のアプリケーションが自分宛てのデータとして受理したという意味ではない。

もしキャプチャが止まらなければ Ctrl-C。bridge ポートが有効・転送状態か、フィルタや宛先が合っているか確認する。

送信後：

~~~bash
sudo ip netns exec sklab2-sw bridge fdb show br br0 | grep '02:00:00:00:00:0a'
~~~

A の MAC に対応する pa のエントリを探す。

## 5-10. 宛先が分かればどうなるか

b から a に送って b のアドレスも学習させる。

~~~bash
sudo ip netns exec sklab2-b \
    python3 "$HOME/socket-lab2/ether-send.py" \
    eth0 02:00:00:00:00:0b 02:00:00:00:00:0a
sudo ip netns exec sklab2-sw bridge fdb show br br0
~~~

MAC B → pb が動的に表示されるか確認する。

次は b のキャプチャと c のキャプチャを同時に起動し、a から b へ送る。

**ターミナル1（b）**

~~~bash
sudo ip netns exec sklab2-b tcpdump -i eth0 -e -nn -c 1 \
    'ether proto 0x88b5'
~~~

**ターミナル2（c）**

~~~bash
sudo timeout 15 ip netns exec sklab2-c tcpdump -i eth0 -e -nn \
    -c 1 'ether proto 0x88b5'
~~~

**ターミナル3（a。c の15秒以内に実行）**

~~~bash
sudo ip netns exec sklab2-a \
    python3 "$HOME/socket-lab2/ether-send.py" \
    eth0 02:00:00:00:00:0a 02:00:00:00:00:0b
~~~

b で見え、c で見えないなら、学習した宛先ポートに限って転送していることが確認できた。c の timeout 終了（終了コード124）は「待っていても観察対象が届かなかった」という実験の観察結果になり得る。

FDB の動的エントリは通信がないとエージングによって消える。時間が空いた場合は b の送信と FDB の確認をもう一度行う。

**この章のまとめ**

- bridge はソフトウェアによる L2 スイッチ。
- port は bridge の接続口、すなわち今回の pa/pb/pc。
- FDB は bridge が受信フレームから学習する MAC → ポートの対応表。
- FDB やスイッチが IP アドレスを必要とするわけではない。

---

# 第6章：IPv4 アドレスを割り当てる

## 6-1. IP アドレスをわざわざ作る理由

ここまで、MAC アドレスだけで一つの Ethernet ネットワーク内の相手へデータを送れた。

しかし、世界中の機器の MAC アドレスを一個ずつ学習・保持し、未知の宛先は世界中へ広げる方式では、ネットワークが大きくなった場合に効率が悪い。

そこで IP（Internet Protocol）は、宛先を階層化できる論理的なアドレスにし、ネットワーク間でパケットを転送するための共通規則を提供する。IP は Ethernet に限らず、異なるリンク層を組み合わせた通信にも使える。

## 6-2. IPv4 の実体と表記

IPv4 アドレスは32ビットの値。10進数で4個の数に区切って書くのは人間に分かりやすくするため。

~~~text
  192       168        10        10
11000000  10101000  00001010  00001010
| 8 bit | | 8 bit | | 8 bit | | 8 bit |
~~~

32ビットそのものには「ここからホスト部」という印がついていない。そこでネットワーク部の長さをプレフィックス長として別に指定する。

`192.168.10.10/24` の /24 は、「先頭24ビットがネットワークを表す」という意味。

~~~text
|----- network: 24 bits ---------|host:8|
11000000 10101000 00001010         00001010
        192.168.10                   10
~~~

位置が24ビットである必要はない。/16 や /28 などでもよい。

## 6-3. サブネットマスクをビット演算で確認する

/24 のサブネットマスクは、ネットワーク部の24ビットが1、残り8ビットが0。

~~~text
IP address:  11000000 10101000 00001010 00001010
Mask:        11111111 11111111 11111111 00000000
AND:         11000000 10101000 00001010 00000000
Network:     192.168.10.0
~~~

つまり単なる論理積。

~~~bash
python3 - <<'PY'
import ipaddress
for addr in ("192.168.10.10/24", "192.168.10.20/24",
             "192.168.20.10/24", "192.168.20.10/16"):
    ip = ipaddress.IPv4Interface(addr)
    network = int(ip.ip) & int(ip.netmask)
    print(addr,
          "mask =", ip.netmask,
          "network =", ipaddress.IPv4Address(network),
          "range =", ip.network)
PY
~~~

最初の二つは 192.168.10.0/24、三つ目は 192.168.20.0/24、四つ目は 192.168.0.0/16 になる。

同じアドレスの数字でもプレフィックス長の違いによってネットワークの範囲は変化する。

**注意：** /24 の例ではアドレスが256個含まれ、一般のホストへ割り当てるのは .1〜.254 で、.0 はネットワークアドレス、.255 はブロードキャストアドレスとして扱うのが普通。ただし /31、/32 などでは特別な規則があるため、この例を全てのプレフィックスにそのまま一般化しない。

## 6-4. a、b、c に IP アドレスを設定する

今回は同じ Ethernet LAN に同じプレフィックスの IP アドレスを割り当てる。人間がアドレスの割り当てを決めている。スイッチが自動的にこの番号を付けるわけではない。

~~~bash
sudo ip -n sklab2-a addr add 192.168.10.10/24 dev eth0
sudo ip -n sklab2-b addr add 192.168.10.20/24 dev eth0
sudo ip -n sklab2-c addr add 192.168.10.30/24 dev eth0
~~~

| 部分 | 意味 |
|---|---|
| -n sklab2-a | a の名前空間の中で操作する |
| addr add | 既存インターフェースに IP アドレスを追加する |
| 192.168.10.10/24 | IPv4 アドレスとプレフィックス長 |
| dev eth0 | eth0 に割り当てる |

~~~bash
sudo ip -n sklab2-a addr show dev eth0
sudo ip -n sklab2-b -br addr
sudo ip -n sklab2-sw -br addr
~~~

a に inet 192.168.10.10/24 が表示される。sw の br0 や pa/pb/pc には、IPv4 アドレスを設定していないはず。

IP アドレスを割り当てても、veth の接続関係、MAC アドレス、bridge の転送規則は変更されていない。異なる層における管理情報を追加しただけ。

## 6-5. もう一つ自動で変化するもの

~~~bash
sudo ip -n sklab2-a -4 route
~~~

出力例：

~~~text
192.168.10.0/24 dev eth0 proto kernel scope link src 192.168.10.10
~~~

`route` は routing table、つまり IP の配送先を決める表。

`proto kernel` は、ここでは通常のアドレス設定に伴いカーネルによって追加された経路ということを示す。

`scope link` はこの経路が直接接続されたリンク上の宛先に対するものであることを示す。

`src` はこの経路で使用する送信元 IP の候補を示す。

この経路表を使って、OS は「192.168.10.20 へは eth0 から直接渡せる」と判断できる。

**ここまでの確認**

Q. スイッチに IP アドレスを設定したか？  
A. いいえ。今回の sw は Ethernet フレームを転送するためにだけ使用する。

Q. IP アドレスのネットワーク部はスイッチが決めたのか？  
A. いいえ。IP の設定を行った管理者が、この実験ではプレフィックスを決めている。

Q. ルーティングテーブルを手動で書いたか？  
A. まだ書いていない。直接接続された経路が通常の IP アドレス設定によってカーネルに作られている。

---

# 第7章：ARP、FDB、ルーティングテーブルを区別する

## 7-1. IP アドレスが分かっていても Ethernet には MAC が必要

a が b 宛ての IP パケットを送る例を考える。

~~~text
a が指定する IP の宛先：192.168.10.20

Ethernet が必要とする MAC の宛先：？
~~~

これを調べる ARP（Address Resolution Protocol）を使用する。

ここで「ルーティングテーブルで eth0 を選ぶ」と「eth0 からどの MAC に送るかを調べる」は別の処理だと意識してほしい。

## 7-2. 同じ LAN の宛先への経路を確認

~~~bash
sudo ip -n sklab2-a route get 192.168.10.20
~~~

表示例：

~~~text
192.168.10.20 dev eth0 src 192.168.10.10 uid 0
~~~

`route get` は「もしこの宛先に IP パケットを送るなら、どの経路を使うか？」という経路検索。これ自体は通常、対象PCへの通信を発生させない。

この結果には次ホップの `via` がない。直接接続された LAN 内の b に送るという判断。

## 7-3. ARP テーブルの状態を観察する

~~~bash
sudo ip -n sklab2-a -4 neigh show
~~~

`neigh` は neighbor（近隣）。IP アドレスと同じリンク上の通信相手のリンク層アドレスとの対応情報を管理する。IPv4 では ARP の情報、IPv6 では Neighbor Discovery の情報が含まれる。

初期状態では何も表示されないことがある。

## 7-4. ARP の発生と IP の送受信を実験する

**ターミナル1（a の eth0 をキャプチャ）**

~~~bash
sudo ip netns exec sklab2-a tcpdump -i eth0 -e -nn 'arp or icmp'
~~~

**ターミナル2**

~~~bash
sudo ip -n sklab2-a -4 neigh flush dev eth0
sudo ip netns exec sklab2-a ping -c 2 192.168.10.20
~~~

`neigh flush` は a の実習用 IPv4 近隣情報だけを消して、次回送信で ARP が必要になるようにする。通常のPCの近隣情報は変更しない。

`ping` は ICMP Echo Request という IP 上の制御メッセージを送り、その返答を確認する。TCP ではない。

キャプチャの概略：

~~~text
A -> ff:ff:ff:ff:ff:ff
   ARP request: 192.168.10.20 を持っているのは誰か？

B -> A
   ARP reply: 192.168.10.20 は MAC 02:...:0b

A -> B
   IPv4 192.168.10.10 > 192.168.10.20: ICMP echo request

B -> A
   IPv4 192.168.10.20 > 192.168.10.10: ICMP echo reply
~~~

`-c 2` は ping の要求を2回送る指定。両方で応答が出れば成功。1回目の前に ARP が発生し、2回目では学習済みの情報を利用できる場合が多い。

Ctrl-C で tcpdump を終了する。

## 7-5. ARP の通信内容をもう少し丁寧に読む

1. a のカーネルは IP の宛先を見て経路を調べる。
2. 直接接続されている eth0 を選ぶ。
3. b の MAC が分からないので、Ethernet ブロードキャスト（ff:ff:ff:ff:ff:ff）へ ARP Request を送る。
4. LAN の機器は ARP Request を受信する。b が自分の IP への問い合わせに答える。
5. a は b の IP と MAC の対応を近隣テーブルに登録する。
6. a はその MAC を宛先とした Ethernet フレームに IP パケットを入れて送る。
7. スイッチは IP アドレスではなく、フレームの宛先 MAC を利用して転送する。

同じ LAN 内で ARP が解決できない場合、IP パケットを配送できず、ping が失敗することがある。

## 7-6. 三種類のテーブルを実際に見比べる

~~~bash
sudo ip netns exec sklab2-sw bridge fdb show br br0
sudo ip -n sklab2-a -4 neigh show
sudo ip -n sklab2-a -4 route
~~~

| 誰が持つ？ | 表の名前 | 入力 | 結果 |
|---|---|---|---|
| sw の bridge | FDB | 宛先 MAC | bridge のポート pb など |
| a の IP スタック | 近隣テーブル | 次の転送先 IP | 宛先 MAC |
| a の IP スタック | ルーティングテーブル | 宛先 IP・プレフィックス | 出力デバイス、必要なら次ホップ IP |

三つの対応関係で、一つの配送が成立している。

**確認問題**

Q. ARP が FDB を直接設定するのか？  
A. いいえ。ARP の Ethernet フレームをスイッチが観察した結果として送信元 MAC を学習する場合はあるが、FDB の学習には ARP の中身を理解する必要はない。

Q. IP ヘッダと Ethernet ヘッダの間にはどんな関係があるか？  
A. IPv4 パケットを Ethernet のペイロードとして格納する。Ethernet の宛先はリンク上の受け渡し相手、IP の宛先は IP 通信の最終的な配送先を示す（通常の NAT を行わない通信の場合）。

---

# 第8章：二つのネットワークの間にルーターを作る

## 8-1. Ethernet スイッチを増やすのとどう違うか

スイッチ同士を単純につなげて一つの L2 ネットワークを大きくする方法もある。だが今回は二つの**別々の IP ネットワーク**を維持し、間の IP パケット転送はルーターに任せる。

ルーターとは、通常複数のネットワークに接続点を持ち、受け取った IP パケットを経路に従って別のインターフェースへ転送できるシステム。

ルーター専用の OS や装置でなくてもよい。本質的には IP パケットの転送を行うコンピュータである。今回 Linux 名前空間の r をそのように動作させる。

今回作る図：

~~~text
LAN 1 (192.168.10.0/24)
a ---+
b ---+--- br0 --- eth0 [ r ] eth1 --- eth0 d
c ---+            .10.1      .20.1        .20.10
                            LAN 2 (192.168.20.0/24)
~~~

LAN 2 は r と d の直接接続。Ethernet の二台直結も独立した一つの LAN と考えられるので、二つ目のスイッチを作らなくてよい。r と d の間には LAN 1 のスイッチを経由しない専用の veth 接続を用意する。

## 8-2. ルーター r を作る

~~~bash
sudo ip netns add sklab2-r

sudo ip link add sklab2-hr type veth peer name sklab2-sr
sudo ip link set sklab2-hr netns sklab2-r
sudo ip link set sklab2-sr netns sklab2-sw

sudo ip -n sklab2-r link set sklab2-hr name eth0
sudo ip -n sklab2-sw link set sklab2-sr name pr
sudo ip -n sklab2-sw link set pr master br0

sudo ip -n sklab2-r link set eth0 address 02:00:00:00:00:a1
sudo ip -n sklab2-r link set eth0 up
sudo ip -n sklab2-r link set lo up
sudo ip -n sklab2-sw link set pr up

sudo ip -n sklab2-r addr add 192.168.10.1/24 dev eth0
~~~

ここでは r の eth0 を既存 LAN 1 に接続した。まだ r は LAN 1 の機器でしかない。

~~~bash
sudo ip -n sklab2-r route
sudo ip netns exec sklab2-a ping -c 1 192.168.10.1
~~~

a から r の LAN 1 側への ping は成功するはず。この ping は r 自身宛てなので、ルーターの IP 転送機能は不要である。

## 8-3. LAN 2 と d を作る

~~~bash
sudo ip netns add sklab2-d

sudo ip link add sklab2-rd type veth peer name sklab2-dr
sudo ip link set sklab2-rd netns sklab2-r
sudo ip link set sklab2-dr netns sklab2-d

sudo ip -n sklab2-r link set sklab2-rd name eth1
sudo ip -n sklab2-d link set sklab2-dr name eth0

sudo ip -n sklab2-r link set eth1 address 02:00:00:00:00:d1
sudo ip -n sklab2-d link set eth0 address 02:00:00:00:00:0d

sudo ip -n sklab2-r link set eth1 up
sudo ip -n sklab2-d link set eth0 up
sudo ip -n sklab2-d link set lo up

sudo ip -n sklab2-r addr add 192.168.20.1/24 dev eth1
sudo ip -n sklab2-d addr add 192.168.20.10/24 dev eth0
~~~

r に二つ目のインターフェース eth1 がある。二つのインターフェースに異なるネットワークプレフィックスを割り当てた。

~~~bash
sudo ip -n sklab2-r -br addr
sudo ip -n sklab2-r -4 route
~~~

期待される二つの経路：

~~~text
192.168.10.0/24 dev eth0 proto kernel scope link src 192.168.10.1
192.168.20.0/24 dev eth1 proto kernel scope link src 192.168.20.1
~~~

そして r 自身から d への通信はできる。

~~~bash
sudo ip netns exec sklab2-r ping -c 1 192.168.20.10
~~~

ここまでは、二つのネットワークのそれぞれに r が所属している状態。

## 8-4. a から d へ送る経路がない

~~~bash
sudo ip -n sklab2-a route get 192.168.20.10
~~~

a にとって d の IP は直接接続された 192.168.10.0/24 に含まれない。また a の経路表には 192.168.20.0/24 への経路をまだ登録していない。

このため、通常 Network is unreachable などになる。

a と d が「物理的に r を介してつながっている」ことと、a が目的地への IP 経路を知っていることは別である。

## 8-5. 次ホップを指定する

次ホップは、最終的な宛先への途中で、まずパケットを渡す相手。

a に以下を設定する。

~~~bash
sudo ip -n sklab2-a route add 192.168.20.0/24 via 192.168.10.1 dev eth0
~~~

分解すると、

- route add：経路テーブルに新しい経路を追加。
- 192.168.20.0/24：この範囲の宛先への経路。
- via 192.168.10.1：次ホップは r の LAN 1 側 IP。
- dev eth0：a が使用する出力インターフェース。

これは新しい物理ケーブルを作る操作ではない。a の OS が IP パケットの配送方法を判断するときの管理情報を追加する。

戻り道も d に設定する。

~~~bash
sudo ip -n sklab2-d route add 192.168.10.0/24 via 192.168.20.1 dev eth0
~~~

d が a に返事をするためにも経路情報が必要だからだ。

経路検索を再実行する。

~~~bash
sudo ip -n sklab2-a route get 192.168.20.10
sudo ip -n sklab2-d route get 192.168.10.10
~~~

a の出力例：

~~~text
192.168.20.10 via 192.168.10.1 dev eth0 src 192.168.10.10
~~~

`via` と最終宛先が異なることを確かめよう。

直接接続された経路とは別に、このように人間が設定した経路が静的経路（static route）。

## 8-6. まだ r は転送できない状態と比較する

r の名前空間内で IPv4 の転送をいったん無効にする。

~~~bash
sudo ip netns exec sklab2-r sysctl -w net.ipv4.ip_forward=0
sudo ip netns exec sklab2-a ping -c 1 -W 2 192.168.20.10
~~~

応答なし、または到達不可などとなることを確認する。

`sysctl` は実行中のカーネルの設定値を操作するコマンド。`-w` は書き込み。ここでは r のネットワーク名前空間内の IPv4 転送設定だけを変更する。

続いて転送を有効にする。

~~~bash
sudo ip netns exec sklab2-r sysctl -w net.ipv4.ip_forward=1
sudo ip netns exec sklab2-a ping -c 2 192.168.20.10
~~~

今回の設定で、通常は a から d への ping が成功する。

ここで r がルーターとして動作する。

- r 自身宛てのパケットだけを処理する通常のホスト動作に加え、
- 自分自身が最終宛先でない IP パケットを受け取り、
- r のルーティングテーブルを検索して、
- 別のインターフェースから転送する。

実際のルーターや Linux にはさらに firewall、ルーティングポリシーなどが関わる場合がある。

失敗する場合は、a と d の経路、r の ip_forward、四つの IP アドレスとプレフィックス、r の両方の eth の状態を調べる。詳しくは付録。

## 8-7. ルーティングテーブルは誰が設定するのか

ここまで実際に次の二つを行った。

- a や r に IP アドレスを割り当てた結果、カーネルが直接接続された経路を追加した。
- a や d の遠いネットワークへの経路は人間が `ip route add` で追加した。

実際のネットワークでは DHCP クライアントやネットワーク設定サービスが、アドレスやルーターの情報を受け取ってカーネルに設定することもある。インターネット上のルーターでは OSPF や BGP などの経路情報を交換するプロトコルも用いる。この場合、ルーティングデーモンなどのソフトウェアがカーネルに経路を設定・更新する。

カーネルが自動的に世界中のネットワークを発見するわけではない。

## 8-8. default route は何か

ここでは行き先 192.168.20.0/24 の経路を個別に設定した。普段のPCでは、すべての遠方ネットワークの経路を手作業で設定する代わりに、他の適切な経路がない場合に使う default route がよく設定される。

通常のPCで**表示だけ**する。

~~~bash
ip -4 route
~~~

例：

~~~text
default via 192.168.1.1 dev enp3s0
192.168.1.0/24 dev enp3s0 proto kernel scope link ...
~~~

これがインターネット側の多くの宛先を家庭のルーターへ任せられる理由。default は最も広い 0.0.0.0/0 の経路。通常、経路選択では宛先に一致するより長いプレフィックスが優先される。

今回の隔離ネットワークでは default を追加する必要はないので、設定しない。

---

# 第9章：パケットの中身を両側で比較する

## 9-1. 最終宛先と次ホップは違う

a から d に送る場合。

~~~text
IP packet:  a (192.168.10.10) ---> d (192.168.20.10)
                     目的地は最初から d

LAN 1 の Ethernet:  a (MAC ...:0a) ---> r eth0 (MAC ...:a1)
LAN 2 の Ethernet:  r eth1 (MAC ...:d1) ---> d (MAC ...:0d)
~~~

物理的な Ethernet の範囲が変わると、宛先 MAC と送信元 MAC が変わる。

NAT を行わない通常の転送では、IP の送信元・宛先は最終的なつながりを示すので、r を通過しても保たれる。ただし IPv4 の TTL（Time To Live）など一部のフィールドはルーターが更新する。

## 9-2. r の両側で同じパケットをキャプチャする

**ターミナル1（r の LAN 1 側）**

~~~bash
sudo ip netns exec sklab2-r tcpdump -i eth0 -e -nn -v -c 2 icmp
~~~

**ターミナル2（r の LAN 2 側）**

~~~bash
sudo ip netns exec sklab2-r tcpdump -i eth1 -e -nn -v -c 2 icmp
~~~

`-v` は詳細表示。TTL などのヘッダ情報を確認したいので付けている。

**ターミナル3（a）**

~~~bash
sudo ip netns exec sklab2-a ping -c 1 192.168.20.10
~~~

それぞれ2個の ICMP パケット（echo request と echo reply）が見えるはず。エラーが発生する場合や通信が余分にある場合は、出力が異なることもある。

## 9-3. Echo Request の内容を比較

| 項目 | r の eth0 | r の eth1 |
|---|---|---|
| 送信元 MAC | 02:...:0a（a） | 02:...:d1（r の右側） |
| 宛先 MAC | 02:...:a1（r の左側） | 02:...:0d（d） |
| 送信元 IP | 192.168.10.10 | 192.168.10.10 |
| 宛先 IP | 192.168.20.10 | 192.168.20.10 |
| TTL（例） | 64 | 63 |

TTL はルーターが転送するごとに減らす。0 になるようなパケットは転送しない。無限にルーター間を回り続けることを防止する役割がある。IPv4 ヘッダのチェックサムも更新される。

## 9-4. ARP は最終宛先を探しているのか？

~~~bash
sudo ip -n sklab2-a -4 neigh show
sudo ip -n sklab2-r -4 neigh show
sudo ip -n sklab2-d -4 neigh show
~~~

a では一般に 192.168.10.1（r の eth0）に対応する MAC が表示される。直接つながっていない d の MAC は a が知る必要がない。

r は d と同じ LAN にいるので、d の IP に対応する MAC を調べている。

これは次の処理順序から理解できる。

~~~text
最終宛先 IP を指定
   ↓
ルーティングテーブルで出口と次ホップを決定
   ↓
次ホップ IP に対する MAC を近隣テーブルで検索
   ↓
なければ同じ Ethernet リンク上で ARP
   ↓
Ethernet フレームを作り送信
   ↓
次のルーターも同じことを行う
~~~

IP アドレスと MAC アドレスの違いがここに表れている。大きなネットワークをまたいだ IP の配送と、それぞれのリンク上のデータ転送という役割の違いだ。

---

# 第10章：TCP とポート番号

## 10-1. IP で通信できるのに TCP が必要なのはなぜか

IP はネットワークをまたいでパケットを送れるようにする。しかし IP だけでは、パケットを確実に届けたり、正しい順序で渡したりする保証はない。また、受信したコンピュータでどのアプリケーションの通信なのかを判断するための仕組みが別に必要になる。

TCP（Transmission Control Protocol）を IP の上に置くことで、双方向の信頼性を備えたバイトストリームをアプリケーションに提供する。通信障害が解消できなければ接続失敗として扱われるので、どんな場合でも必ず届くという意味ではない。

ping が成功しても TCP の特定のポートが接続可能とは限らない。ping は ICMP を利用しているからだ。

## 10-2. TCP のポート番号の実体

TCP ヘッダには送信元ポート（16ビット）と宛先ポート（16ビット）が存在する。

~~~text
A: 192.168.10.10:48231   ← TCP connection →   D:192.168.20.10:5000
~~~

ここで 5000 は実際の装置の接続口ではなく、TCP ヘッダに含まれる論理的な整数。5000 の16進数表記は 0x1388 で、ネットワークではビッグエンディアンの順序 13 88 として表される。

カーネル内のソケット管理情報としても、ローカルポート・リモートポートが保持される。

通常、接続済み TCP ソケットは次の4つ組を使って区別できる。

- ローカル IP アドレス
- ローカルポート番号
- リモート IP アドレス
- リモートポート番号

同じ port 5000 へ複数のクライアントが接続しても、他の値が異なればそれらを区別できる。TCP と UDP のポートの管理も区別される。

ポート番号をプロセスの番号（PID）やファイルディスクリプタと同一視しないこと。

## 10-3. TCP 接続の確立とは何か

コンピュータ同士を結ぶケーブルをつけることではなく、二つの TCP 実装の間で接続状態やシーケンス番号を準備すること。

通常の3ウェイハンドシェイク：

~~~text
Client              Server
   | ---- SYN ---->    |
   | <- SYN + ACK -    |
   | ---- ACK ---->    |
   |   接続状態確立    |
~~~

TCP はバイト列にシーケンス番号を付ける。ACK 番号は次に期待する番号を示す。消失したバイト列の再送、順序の再構成、重複の処理、受信側の余裕に応じた制御、ネットワーク混雑への対応などを行う。

TCP の ACK は相手側 TCP 実装がデータを受け取ったことに関係する。相手のユーザーが文字を読んだことまでは保証しない。

## 10-4. まだプログラムを書かず、TCP 通信を試す

既に a と d がルーターを介して IP 通信できる。d をサーバー、a をクライアントとして nc で接続してみる。

**ターミナル1（d）**

~~~bash
sudo ip netns exec sklab2-d nc -l 5000
~~~

`-l` は listen（待ち受け）。d の名前空間内で TCP ポート5000の接続要求を待つ。

**ターミナル2（r でパケットを観察）**

~~~bash
sudo ip netns exec sklab2-r tcpdump -i eth0 -e -nn \
    'tcp port 5000'
~~~

**ターミナル3（a）**

~~~bash
sudo ip netns exec sklab2-a nc 192.168.20.10 5000
~~~

画面に文字を入力して Enter。d の端末に表示されるはず。

もう一つのターミナルで：

~~~bash
sudo ip netns exec sklab2-d ss -ltn
sudo ip netns exec sklab2-d ss -tn
sudo ip netns exec sklab2-a ss -tn
~~~

- ss：socket statistics。ネットワーク名前空間のソケットを観察。
- -l：待ち受け中を表示する。
- -t：TCP だけを表示する。
- -n：IP やポート番号を数値で表示する。

接続中の表示例：

~~~text
ESTAB ... 192.168.20.10:5000 192.168.10.10:48231
~~~

クライアント側のポートは実際にはOSが決めるため、例とは異なる。

tcpdump には接続開始を示す SYN、ACK などが表示される。Wireshark のような GUI がなくても観察できる。

実験後は nc と tcpdump を Ctrl-C で止める。nc はバージョンによって細部の振る舞いが異なるので、この教材は netcat-openbsd を想定している。

---

# 第11章：ソケットとはカーネルの何なのか

## 11-1. ソケットという言葉を分解する

ソケットは「LAN ケーブルの穴」や「TCP ポート5000」そのものではない。

OS カーネルが管理する通信端点で、ユーザープロセスはそれをファイルディスクリプタで扱う。

~~~text
process A
  int fd = 3
       |
       ↓ プロセスの fd テーブル
  struct file
       |
       ↓
  struct socket
       |
       ↓
  TCP 固有の状態・管理情報
  ・ローカル／リモートアドレス
  ・ポート、接続状態
  ・送受信キューなど
~~~

Linux の実装では、`struct socket`、`struct sock`、TCP 固有の `struct tcp_sock` などの構造体が関わる。この図は概念的な構造で、正確な全ポインタやメンバの配置を再現したものではない。

## 11-2. socket() は何をやっているのか

~~~c
int fd = socket(AF_INET, SOCK_STREAM, 0);
~~~

- AF_INET：IPv4 アドレスを使用する通信ファミリ。
- SOCK_STREAM：順序のあるバイトストリーム型。
- 0：この組合せのデフォルトプロトコルを利用する。通常 TCP になる。

Linux は通信管理用オブジェクトを確保し、プロトコル固有の管理情報を初期化する。そのオブジェクトをプロセスの fd テーブルで参照できるようにし、fd を返す。まだ相手やポートが決まっていないソケットなので、通常、この呼び出しだけでは TCP の SYN は送信されない。

`AF_PACKET` で Ethernet フレームを作った第4章のソケットとは種類が違う。同じ socket API でも、何を指定するかによって異なる通信手段を選択できる。

## 11-3. fd とポートと PID は違う

| 値の例 | 何を表す？ | 誰が使う？ |
|---|---|---|
| 192.168.20.10 | IP 通信の宛先 | IP の処理 |
| 5000 | TCP の通信端点を識別する情報 | TCP の処理 |
| 3 | プロセス内でカーネルオブジェクトを参照する番号 | プロセス、システムコール |
| 12345 | プロセスの識別番号 | OS のプロセス管理 |

別のプロセスにも fd 3 が存在することがあるが、通常はそれぞれの fd テーブルで異なる意味を持つ。逆に同じソケットを dup() や fork() などで複数の fd から参照することも可能。

## 11-4. 最小のソケット通信（TCP/IP を使わない）

ネットワークの理解とは別に、ソケットは同じカーネル内の IPC にも使えるという事実を確認する。

次のソースを `pair.c` として保存。

~~~c
/* pair.c */
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
#include <sys/socket.h>
#include <sys/wait.h>

int main(void)
{
    int fd[2];
    char c = 'A';
    pid_t child;

    if (socketpair(AF_UNIX, SOCK_STREAM, 0, fd) < 0) {
        perror("socketpair");
        return EXIT_FAILURE;
    }

    child = fork();
    if (child < 0) {
        perror("fork");
        return EXIT_FAILURE;
    }

    if (child == 0) {
        close(fd[0]);
        if (read(fd[1], &c, 1) != 1) {
            fprintf(stderr, "child: could not receive a byte\n");
            return EXIT_FAILURE;
        }
        printf("Child received: %c\n", c);
        close(fd[1]);
        return EXIT_SUCCESS;
    }

    close(fd[1]);
    if (write(fd[0], &c, 1) != 1) {
        fprintf(stderr, "parent: could not send a byte\n");
        close(fd[0]);
        waitpid(child, NULL, 0);
        return EXIT_FAILURE;
    }
    close(fd[0]);
    {
        int status;
        if (waitpid(child, &status, 0) < 0 ||
            !WIFEXITED(status) || WEXITSTATUS(status) != 0)
            return EXIT_FAILURE;
    }
    return EXIT_SUCCESS;
}
~~~

~~~bash
cd ~/socket-lab2
cc -Wall -Wextra -O2 pair.c -o pair
./pair
~~~

期待する表示：

~~~text
Child received: A
~~~

何が起きたか？

- socketpair()：接続済みの二つの AF_UNIX ソケットを生成する。
- fork()：親と子が二つの fd の参照を共有した状態になる。
- 親は使わない端（fd[1]）を閉じ、子は反対の端（fd[0]）を閉じる。
- 親は write() でソケットから一文字を送信し、子は read() で取り出す。
- waitpid() で子プロセスの終了を待つ。

この実験では IP も TCP も Ethernet も使わない。Linux のカーネル内でプロセス間通信を実現している。

~~~text
親のメモリ → write() → カーネル内のソケット
                                ↓
                     read() ← 子のメモリ
~~~

正確にはカーネルが受信側ユーザー空間へデータを渡すので、最終的な流れは「親のメモリ → カーネル → 子のメモリ」。通常、親が子のアドレス空間に直接書き込んでいるのではない。

**TCP/IP ソケットはこの考え方を、異なるコンピュータ上のプロセス間でも利用できるようにした通信手段の一つ**と考えると理解しやすい。

---

# 第12章：C 言語で一文字を送信する

## 12-1. 最初に呼ぶシステムコールの関係

~~~text
Server                          Client
socket()                        socket()
bind()
listen()
accept() ←─ 接続が確立 ─────── connect()
recv()   ←─ 文字 A ─────────── send()
close()                         close()
~~~

サーバーの accept() は、待ち受けている元のソケットに対して、確立された接続を扱う別のソケットを返す。

socket() がソケットを生成し、bind() がローカルアドレスを関連付け、listen() が待ち受け状態にする。クライアントの connect() は接続を確立する。この四つは全て別の操作。

## 12-2. server.c を作る

~~~c
/* server.c */
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
#include <sys/socket.h>
#include <netinet/in.h>
#include <arpa/inet.h>

#define PORT 5000

static void die(const char *msg)
{
    perror(msg);
    exit(EXIT_FAILURE);
}

int main(int argc, char **argv)
{
    int listen_fd, conn_fd;
    struct sockaddr_in addr = {0};
    char c;
    ssize_t n;

    if (argc != 2) {
        fprintf(stderr, "Usage: %s BIND_IP\n", argv[0]);
        return EXIT_FAILURE;
    }

    listen_fd = socket(AF_INET, SOCK_STREAM, 0);
    if (listen_fd < 0)
        die("socket");

    addr.sin_family = AF_INET;
    addr.sin_port = htons(PORT);
    if (inet_pton(AF_INET, argv[1], &addr.sin_addr) != 1) {
        fprintf(stderr, "Invalid IPv4 address\n");
        return EXIT_FAILURE;
    }

    if (bind(listen_fd, (struct sockaddr *)&addr, sizeof(addr)) < 0)
        die("bind");

    if (listen(listen_fd, 5) < 0)
        die("listen");

    printf("Listening on %s:%d, listen_fd=%d\n", argv[1],
           PORT, listen_fd);
    fflush(stdout);

    conn_fd = accept(listen_fd, NULL, NULL);
    if (conn_fd < 0)
        die("accept");

    printf("Connected, conn_fd=%d\n", conn_fd);
    fflush(stdout);

    n = recv(conn_fd, &c, 1, 0);
    if (n < 0)
        die("recv");
    if (n == 1)
        printf("Received: %c\n", c);
    else
        puts("Peer closed before sending a byte.");

    close(conn_fd);
    close(listen_fd);
    return EXIT_SUCCESS;
}
~~~

## 12-3. サーバーの各行は何をしているのか

### struct sockaddr_in

ユーザープロセスが IP アドレスやポートなどをカーネルへ渡すために使う構造体。カーネル内部のソケットそのものではない。

| メンバ | 説明 |
|---|---|
| sin_family | IPv4: AF_INET |
| sin_port | 16ビットの TCP/UDP ポート（ネットワークバイトオーダー） |
| sin_addr | IPv4 アドレス（ネットワークバイトオーダー） |

`inet_pton` は 127.0.0.1 などの文字列表現を、対応するバイナリのアドレスへ変換する。成功時は1を返す。

`htons` は host to network short。16ビットの値をネットワークバイトオーダーへ変換する。5000 は 0x1388。TCP ヘッダ上では 13 88 のバイト順。CPU 内での整数のバイト順はアーキテクチャによって違うことがあるため変換する。

### bind()

~~~c
bind(listen_fd, (struct sockaddr *)&addr, sizeof(addr));
~~~

- listen_fd：設定対象を参照するファイルディスクリプタ。
- 第2引数：設定したいアドレス構造体の先頭へのポインタ。汎用の sockaddr ポインタ型に変換する。
- 第3引数：構造体のバイト数。

ローカル IP とポートを関連付ける。指定したアドレスがその名前空間に存在しないなどの場合や、同じ条件のポートが既に確保されている場合は失敗することがある。

### listen()

~~~c
listen(listen_fd, 5);
~~~

待ち受け用の TCP ソケットにする。第2引数は接続を待機させるキュー（Linux では原則として確立済みで accept 前の接続）の長さに関係する backlog。最大同時ユーザー数を5人にする指定ではない。

### accept()

~~~c
conn_fd = accept(listen_fd, NULL, NULL);
~~~

接続が利用可能になるまで通常はブロックし、確立済み接続の新しい fd を返す。二つの NULL は相手のアドレス情報を今回は受け取らないという指定。

元の listen_fd は待ち受け用として残る。本格的なサーバーでは accept() を繰り返すことで複数の接続を扱う。

### recv()

~~~c
recv(conn_fd, &c, 1, 0)
~~~

conn_fd の受信データを最大1バイト、c のメモリに渡す。最後の 0 は追加フラグなしという意味。

戻り値：
- 正の値：受け取ったバイト数。
- 0：TCP の相手が順序立てて送信側を閉じ、残っているデータも読み終わった状態。
- -1：エラー。

TCP にはメッセージ境界がないため、一般に要求したバイト数全部が一度に返るとは限らない。

## 12-4. client.c を作る

~~~c
/* client.c */
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
#include <sys/socket.h>
#include <netinet/in.h>
#include <arpa/inet.h>

#define PORT 5000

static void die(const char *msg)
{
    perror(msg);
    exit(EXIT_FAILURE);
}

int main(int argc, char **argv)
{
    int fd;
    struct sockaddr_in addr = {0};
    char c = 'A';
    ssize_t n;

    if (argc != 2) {
        fprintf(stderr, "Usage: %s SERVER_IP\n", argv[0]);
        return EXIT_FAILURE;
    }

    fd = socket(AF_INET, SOCK_STREAM, 0);
    if (fd < 0)
        die("socket");

    addr.sin_family = AF_INET;
    addr.sin_port = htons(PORT);
    if (inet_pton(AF_INET, argv[1], &addr.sin_addr) != 1) {
        fprintf(stderr, "Invalid IPv4 address\n");
        return EXIT_FAILURE;
    }

    if (connect(fd, (struct sockaddr *)&addr, sizeof(addr)) < 0)
        die("connect");

    n = send(fd, &c, 1, MSG_NOSIGNAL);
    if (n < 0)
        die("send");
    if (n != 1) {
        fprintf(stderr, "Could not send one byte\n");
        return EXIT_FAILURE;
    }

    close(fd);
    return EXIT_SUCCESS;
}
~~~

### connect()

サーバーの IP とポートを指定して、TCP 接続を開始する。通常のブロッキングソケットでは接続成功またはエラーまで待つ。

クライアントは bind() を明示的に呼んでいないので、通常 OS が経路に合う送信元 IP と未使用のローカルポートを選ぶ。

### send()

~~~c
send(fd, &c, 1, MSG_NOSIGNAL)
~~~

ここでは接続済み fd に対して、c のアドレスから1バイトをカーネルへ渡すよう要求する。

MSG_NOSIGNAL は Linux のフラグで、相手が閉じたソケットへの送信で SIGPIPE を発生させず、エラーとして扱いやすくする。

send() が成功しても、相手アプリケーションが受信したことまで意味しない。基本的にはローカル側のカーネルが送信用としてデータを受け付けたことを示す。

長いメッセージでは部分送信があり得るので、戻り値を確認して残りを再送する処理が必要。今回は1バイトの最小実験である。

### close()

fd の参照を閉じる。複数の fd が同じソケットを参照している場合、close() 一回ですぐソケット全体が消えるとは限らない。本教材では各プロセスによる最後の参照を閉じるので TCP の終了処理につながる。

## 12-5. コンパイル

~~~bash
cd ~/socket-lab2
cc -Wall -Wextra -O2 server.c -o server
cc -Wall -Wextra -O2 client.c -o client
~~~

-Wall と -Wextra は警告を有効にする。ソケットはカーネルが実装していて、ユーザー側は標準のソケット API を使う。

## 12-6. まずはループバックで通信する

実習ネットワークとは別に、実機の loopback（127.0.0.1）で実行してよい。外部のマシンに待ち受けを公開しない。

**ターミナル1**

~~~bash
cd ~/socket-lab2
./server 127.0.0.1
~~~

**ターミナル2**

~~~bash
cd ~/socket-lab2
./client 127.0.0.1
~~~

サーバーの期待する表示：

~~~text
Listening on 127.0.0.1:5000, listen_fd=3
Connected, conn_fd=4
Received: A
~~~

3 や 4 は例。プロセスが持つ他の fd によって変わる。

どうして別の接続済み fd が必要なのか。listen_fd を残せば、既に接続したクライアントとの通信を続けながら、他のクライアントの新しい接続も受け付けられるから。

今回は一人・一文字だけ処理して終了する学習用のプログラム。チャットサーバーではない。

## 12-7. カーネル内のソケットを観察する

もう一度サーバーを起動し、クライアントはまだ起動しない。

~~~bash
ss -ltn
pgrep -x server
~~~

待ち受け中の 127.0.0.1:5000 を探す。pgrep で得た自分のサーバーの PID を使って、別端末で確認する。

~~~bash
ls -l /proc/実際のPID/fd
~~~

`実際のPID` を数字に置き換えること。たとえば /proc/12345/fd。

出力の例：

~~~text
0 -> /dev/pts/1
1 -> /dev/pts/1
2 -> /dev/pts/1
3 -> socket:[123456]
~~~

0、1、2 は典型的には標準入力、標準出力、標準エラー出力。3 は今回得たソケットの fd。socket:[...] はカーネル資源に対応する表示で、5000 という TCP ポート番号ではない。

## 12-8. なぜ止まっているのか（ブロック）

サーバーだけを起動している状態では、accept() で接続を待つ。

~~~bash
nc 127.0.0.1 5000
~~~

この接続を開始すると、サーバーの accept() は接続済み fd を得て戻る。その後、まだ一文字も入力していなければ recv() で待つ。

netcat の端末に A を入力し Enter すれば recv() が一文字を受け取る。

ブロックとは、「プロセスが今すぐ処理できるデータがなく、その処理が可能になるまで OS に待たせてもらっている」状態。通常はカーネルのスケジューラが別の実行可能なスレッドなどへ CPU を割り当てる。ずっと CPU を回して待つ busy wait とは異なる。

## 12-9. strace で実際のシステムコールを観察する

前のサーバーが終わっていることを確認して、再起動する。

~~~bash
strace -e trace=network ./server 127.0.0.1
~~~

別の端末：

~~~bash
strace -e trace=network ./client 127.0.0.1
~~~

表示されるものの例：

~~~text
socket(AF_INET, SOCK_STREAM, IPPROTO_IP) = 3
connect(3, {sa_family=AF_INET, sin_port=htons(5000), ...}, 16) = 0
sendto(3, "A", 1, MSG_NOSIGNAL, NULL, 0) = 1
~~~

`IPPROTO_IP` が表示されることがあるのは第3引数の値0の表示名であり、今回は IPv4・SOCK_STREAM・0 の組合せで TCP が選ばれる。IP だけを使って TCP が無くなったわけではない。

ユーザー空間の send()/recv() と、カーネルに対して実行されるシステムコール名は、libc の実装等によって sendto()/recvfrom() と表示される場合がある。

## 12-10. tcpdump で A が本当に TCP で送られているか観察する

**ターミナル1**

~~~bash
sudo tcpdump -i lo -nn -X 'tcp port 5000'
~~~

**ターミナル2**

~~~bash
./server 127.0.0.1
~~~

**ターミナル3**

~~~bash
./client 127.0.0.1
~~~

表示を見る。

~~~text
Flags [S]     SYN
Flags [S.]    SYN + ACK
Flags [.]     ACK
Flags [P.]    データ付きセグメントの一例
Flags [F.]    接続終了時の FIN + ACK の一例
~~~

PSH の有無や ACK、FIN がどのようにまとめて送信されるかは状況により変わる。必ずこの順番・個数に完全一致するわけではない。16進数表示の A は 41。ループバックは物理 Ethernet リンクではないが、TCP/IP の処理は行われる。

stop は Ctrl-C。lo のキャプチャは他の通信もあり得るので、フィルタで port 5000 に限定している。

---

# 第13章：ネットワーク越しの受信、Tailscale

## 13-1. 仮想ネットワークの a から d へ送る

これまで作成した二つの LAN を使用する。上の C プログラムそのままで、異なる名前空間上のプロセス間通信を行う。

まず a と d の間の ping を確認：

~~~bash
sudo ip netns exec sklab2-a ping -c 1 192.168.20.10
~~~

**ターミナル1（d 上のサーバー）**

~~~bash
sudo ip netns exec sklab2-d \
    "$HOME/socket-lab2/server" 192.168.20.10
~~~

**ターミナル2（r 左側のキャプチャ）**

~~~bash
sudo ip netns exec sklab2-r tcpdump -i eth0 -e -nn -v \
    'tcp port 5000'
~~~

**ターミナル3（r 右側のキャプチャ）**

~~~bash
sudo ip netns exec sklab2-r tcpdump -i eth1 -e -nn -v \
    'tcp port 5000'
~~~

**ターミナル4（a 上のクライアント）**

~~~bash
sudo ip netns exec sklab2-a \
    "$HOME/socket-lab2/client" 192.168.20.10
~~~

d 側へ A が表示されるはず。r の二つのインターフェースで MAC、IP、TTL、TCP ポートを見比べる。

a の C プログラムは r や bridge の存在を指定していない。カーネルが調べた経路に従って通信しているためだ。

## 13-2. send() の背後で何が起きているか

これまでの観察をすべてつなげる。

~~~text
a のプロセス：char c='A'
           ↓ send(fd, &c, 1, ...)
a カーネル：TCP ソケットの送信用管理情報
           ↓ TCP ヘッダ
           ↓ IP ヘッダ・経路選択・近隣情報
           ↓ Ethernet フレーム
a eth0 → スイッチ（FDB） → r eth0
           ↓ IP 宛先から r の転送経路を検索
r eth1 → 新しい Ethernet フレーム → d eth0
           ↓ IP、TCP に従って処理
d カーネル：該当 TCP ソケットの受信データ
           ↓ recv(fd, ...)
d のプロセス：char c='A'
~~~

アプリケーションが行っているのは socket() などでカーネルの機能を設定し、send() で送信を依頼すること。ルーティング、ARP、Ethernet、TCP の再送などを C のアプリケーションで自分で書いていない。

### 情報はどこに格納されるのか？（一文字の例）

~~~text
Ethernet frame:
+-------------+---------------+---------------------+------+
| Ethernet    | IPv4 header   | TCP header          | 0x41 |
| next-hop MAC| final IP      | ports, seq, ack,... | 'A'  |
+-------------+---------------+---------------------+------+
~~~

概念図のため、具体的なヘッダ長やパディング・FCS は省略している。ヘッダオプション等により、フレームの長さはさまざま。

Preamble・物理信号：実際の物理 NIC と伝送媒体で処理される。今回の veth 実験では物理媒体部分は仮想化されている。

### コピーについて

通常のソケット通信では、送信側のプロセス自身が他のプロセスのメモリ空間に直接書き込むのではない。カーネルがデータを管理し、受信側の recv() でその受信側バッファへ渡す。

ただし、カーネル内の具体的なコピー回数やキューの実装は、ソケット型、ハードウェア、最適化などにより異なるので、この概念図をそのまま Linux の内部メモリコピー回数と思わないこと。

## 13-3. 実際の Raspberry Pi で LAN 通信する

実習の仮想名前空間からではなく、普段の Linux 環境で使用する。

Pi 側で IP を表示：

~~~bash
ip -br -4 addr
~~~

自分の Pi の LAN IP を確認したら、Pi に server.c を移してコンパイルする。

~~~bash
./server 192.168.1.20
~~~

ここでのアドレスは例なので、必ず Pi の実際のアドレスに変更する。

PC 側で client を実行：

~~~bash
./client 192.168.1.20
~~~

同じ LAN 上で、対象ポートへの接続が許可されていれば動作する。普段のルーターのポート開放はしない。ここでは閉じた実習環境でのみ利用する。

## 13-4. Tailscale にすると何が変わるか

Tailscale は通信する端末間に論理的な IP ネットワークを提供する。Linux では一般に tailscale0 などの仮想ネットワークインターフェースを使用する。各端末間には通常 WireGuard に基づく暗号化された経路が構築される。

ソケット API が Tailscale 専用に変わるわけではない。

Pi：

~~~bash
tailscale ip -4
~~~

例として 100.64.10.20 が得られた場合：

~~~bash
./server 100.64.10.20
~~~

PC：

~~~bash
tailscale status
ip route get 100.64.10.20
./client 100.64.10.20
~~~

Tailscale を既に両端末で設定し、アクセス制御によってその相手から TCP port 5000 への接続が許可されていることが前提。

ここでも IP アドレスは実際の Pi の値に変更する。

仮想インターフェースが OS に提供され、IP の経路が設定されるから、今までと同じソケットから TCP 通信を利用できる。通常の物理 Ethernet そのものを延長しているわけではなく、Tailscale のインターフェース上の IP 通信が物理ネットワーク側でさらにカプセル化される場合がある。したがって tailscale0 で常に ARP や MAC ヘッダが見えるとは限らない。

Tailscale の設定がまだの場合は公式の [Linux インストール手順](https://tailscale.com/docs/install/linux) を参照する。

今回の C サーバーにユーザー認証は実装していない。一般公開せず、自分の管理・信頼できる接続者だけで利用する。管理用の SSH なども不要に共有しない。

---

# 第14章：チャットサーバーへの道

ここまでのプログラムは、1接続・1バイトの基本通信しか実装していない。TCP の基本実装を Linux カーネルに任せ、自分はアプリケーションのプロトコルを設計することになる。

## 14-1. TCP は文字列単位の通信ではない

次のように送信した場合：

~~~c
send(fd, "Hello", 5, 0);
send(fd, "World", 5, 0);
~~~

受信側が "Hello" と "World" を二回に分けて受け取るとは限らない。以下のような受信も可能。

~~~text
recv #1: "He"
recv #2: "lloWor"
recv #3: "ld"
~~~

TCP は受信データの順序を保つバイトストリーム。send() の呼び出し単位は通信相手へ伝わらない。

また、送信したい長さと send() の戻り値が一致するとも限らない。残った部分を再度 send() するループを考える。

## 14-2. メッセージ境界を決める

例えば改行を1メッセージの終わりとする独自のプロトコル：

~~~text
Alice: Hello\n
Bob: Hi Alice\n
~~~

受信したバイトをバッファへ追加し、改行が見つかるたびに一行をチャットメッセージとして取り出す。

生のバイトを文字列として扱う場合は文字コード（UTF-8 など）も決めておく。

## 14-3. 順番に開発する

1. 一つの接続で連続した文字列を送る。
2. recv() の戻り値や接続終了、部分送受信を扱う。
3. 改行または長さヘッダによるフレーミングを実装する。
4. accept() の繰り返し、poll() 等で複数の fd を監視する。
5. ある接続から受信したメッセージを他の接続へ送信する。
6. ニックネーム、切断管理、認証、エラー処理などを追加する。

TCP の実装そのものを自作しなくてもよい。ここまで学んできた OS の通信機能の上にチャットサーバーを作ることが目的だ。

---

# 付録 A：後片付け

この版で作った実習環境（sklab2- の名前のデバイス）だけを削除する。第1版の sklab-、普段使っている Ethernet、Wi-Fi、Tailscale は触らない。

まず、実習中に起動した tcpdump、nc、server、client などを終了する。

~~~bash
for ns in sklab2-a sklab2-b sklab2-c sklab2-sw sklab2-r sklab2-d; do
    echo "$ns"
    sudo ip netns pids "$ns"
done
~~~

名前空間内にまだ実習プロセスが残っていれば、自分の操作したターミナルから終了させる。名前空間名を削除しても、プロセスが参照し続けていれば名前空間自体は一時的に残ることがあるので、先にプロセスを止める。

全ての実習用名前空間を閉じる：

~~~bash
sudo ip netns delete sklab2-a
sudo ip netns delete sklab2-b
sudo ip netns delete sklab2-c
sudo ip netns delete sklab2-r
sudo ip netns delete sklab2-d
sudo ip netns delete sklab2-sw
~~~

途中まで実験した場合、未作成の名前空間の削除で「存在しない」と表示されても、それは異常ではない。最後の参照がなくなった名前空間内の veth は削除され、ペアのもう一端も削除される。

~~~bash
sudo ip netns list
ip -br link
~~~

途中の作成失敗などで、名前空間への移動前の実習用 veth が通常の名前空間に残っている場合は、作成時に使用した名前（sklab2-va、sklab2-vb、sklab2-ha など）であることを一つずつ確認してから、そのデバイスだけ `sudo ip link delete デバイス名` で削除する。不明なデバイスは消さない。

ソースコードとバイナリは ~/socket-lab2 に残る。後日再利用してよい。

---

# 付録 B：うまく動かないときに見る順番

操作対象を特定するところから始める。全て通常のPCのネットワークではなく、作った名前空間を指定する。

| 症状 | 確認すること |
|---|---|
| 名前空間作成で Operation not permitted | sudo、カーネル機能、コンテナや WSL の権限。通常の Linux VM で試す |
| Cannot find device | 操作対象の名前空間にそのデバイスがあるか。移動後は通常の名前空間からは見えない |
| File exists | 既に作成していないか。再作成せずに確認する |
| Ethernet フレームが来ない | 両端が UP、bridge に所属、フィルタと MAC が一致、キャプチャを先に開始 |
| ping: Network is unreachable | IP とプレフィックス、route get の結果 |
| Destination Host Unreachable | リンク状態、ARP の結果、IP 重複や誤記など |
| 別 LAN の ping だけ失敗 | r の両側の IP、次ホップ、戻り経路、r の ip_forward |
| bind: Address already in use | 既に別のソケットがポートを使用中か。ss -ltn を確認し、実習用サーバーを止めるか双方のコードのポートを変更 |
| bind: Cannot assign requested address | bind した IP が、そのプロセスの名前空間に設定されているか |
| connect: Connection refused | 指定の IP・ポートへ到達したが、待ち受けソケットがない場合など。server の場所と ss を確認 |
| connect が長時間待つ | 経路、戻り道、ネットワークのアクセス制御、パケット消失などを確認 |
| サーバーを起動すると止まる | accept() 待ちなら正常。クライアントと接続後は recv() で待つこともある |

よく使う観察コマンド：

~~~bash
sudo ip -n sklab2-a -br link
sudo ip -n sklab2-a -br addr
sudo ip -n sklab2-a -4 route
sudo ip -n sklab2-a -4 neigh show
sudo ip netns exec sklab2-sw bridge link
sudo ip netns exec sklab2-sw bridge fdb show br br0
sudo ip netns exec sklab2-r sysctl net.ipv4.ip_forward
sudo ip netns exec sklab2-d ss -ltn
~~~

ネットワーク設定を何となく変更する前に、どの層で通信が途切れているのかを順番に確認する。L2 が壊れているのに TCP のポートを変えても直らない。

---

# 付録 C：用語の辞典

同じ英単語が文脈によって違う意味で使われることがある。

| 用語 | 英語・略 | 何を意味するか |
|---|---|---|
| NIC | Network Interface Controller/Card | 物理的な通信装置の例 |
| link | link | 隣接通信のための接続、または ip link のネットワークデバイス操作対象 |
| interface | interface | OS が通信に利用する論理的接続点 |
| netns | Network Namespace | ネットワーク資源の管理範囲を分ける Linux の機能 |
| veth | Virtual Ethernet | 互いにつながる二つの仮想 Ethernet デバイス |
| bridge | bridge | Ethernet フレームを接続口間で転送する機能 |
| port (bridge) | port | スイッチに参加しているインターフェース、接続口 |
| MAC | Media Access Control | Ethernet では通常48ビットのアドレス |
| FDB | Forwarding Database | MAC アドレス等から bridge の出力口を調べる管理表 |
| L2 | Layer 2 | データリンク層。Ethernet など |
| frame | frame | Ethernet 等のリンク層の転送単位 |
| IPv4 | Internet Protocol version 4 | 32ビットアドレスを使う IP |
| prefix | prefix | IP アドレスのネットワーク側のビット列 |
| CIDR | Classless Inter-Domain Routing | 可変長プレフィックスを用いるアドレス・経路表現の仕組み |
| ARP | Address Resolution Protocol | IPv4 アドレスとローカルリンクのアドレスを対応付ける |
| neigh | neighbor | OS が持つ近隣機器に関する情報 |
| route | route | 宛先のネットワークへ配送する経路 |
| next hop | next hop | IP パケットを直後に渡す機器 |
| gateway | gateway | 他のネットワークへの転送先となるルーターなど |
| TTL | Time To Live | IPv4 の転送回数などを制限する情報 |
| TCP | Transmission Control Protocol | 信頼性のある順序付きバイトストリームを提供する |
| port (TCP) | TCP port | TCP の通信端点を識別する16ビットの番号 |
| SYN / ACK | Synchronize / Acknowledgment | TCP の接続確立などに用いる制御ビット |
| socket | socket | カーネルが管理する通信端点 |
| fd | file descriptor | プロセスがカーネルオブジェクトを参照する整数 |
| bind | bind | ソケットとローカルアドレス等を関連付ける |
| listen | listen | 接続要求を待ち受けるソケットにする |
| accept | accept | 確立された接続を取得する |
| connect | connect | 相手との接続を確立する |
| nc | netcat | ネットワーク通信の実験に使えるコマンド |
| ss | socket statistics | ソケットの情報を表示する |
| strace | system call trace | システムコールの観察 |

---

# 付録 D：理解度チェック

答えをすぐ読まずに自分で説明してみること。

1. 名前空間 a/b を add するだけで二つの通信経路ができたか？
2. veth と bridge は何が違うのか？ なぜ veth は2つの端があるのか？
3. FDB のエントリは誰が何を観察して学習するのか？
4. IPv4 の /24 という規則はどこで指定したか？
5. FDB と ARP テーブルの検索キーはどう違うか？
6. ルーティングテーブルは普通の PC にも存在するのか？
7. なぜ a は別ネットワークにある d の MAC を調べなくてよいのか？
8. r を通過した IPv4 パケットの何が変更され、何が保持されたか？
9. TCP の port 5000 はスイッチの接続口と同じか？
10. socket() の直後に、いつでも TCP の SYN が送られるのか？
11. server の listen_fd と conn_fd は何が違うか？
12. TCP の送信が成功したら相手のユーザーが文字を読んだことになるか？
13. TCP の1回の send() が受信側の1回の recv() に対応するか？

簡潔な答え：

1. いいえ。ネットワーク管理領域だけ。
2. 前者は直結された仮想デバイスのペア、後者は複数の接続口の間でフレームを転送するスイッチ。
3. スイッチ（Linux bridge）が送信元 MAC と受信口の関係から学習。
4. ip addr add のアドレスへ /24 を指定した。
5. FDB は MAC、近隣テーブルは次ホップ IP など。
6. 存在する。
7. a の次ホップは r であり、LAN 2 側の d の MAC は r が調べるから。
8. Ethernet の送受信 MAC はリンクの切り替えで変わる。NAT がないので送受信 IP は保持され、TTL とヘッダチェックサムは更新される。
9. 違う。TCP ヘッダの16ビットの識別情報。
10. いいえ。通常 connect() の際などに通信が始まる。
11. 待ち受け用と、接続済みの通信用。
12. いいえ。相手による処理は別に確認する必要がある。
13. しない。バイト列のストリームなのでメッセージ境界はアプリケーションが定義する。

---

# 付録 E：参考資料と検証範囲

理解の補完に使用できる公式情報・実装資料：

- [network_namespaces(7)](https://www.man7.org/linux/man-pages/man7/network_namespaces.7.html)
- [Linux Ethernet Bridging — カーネルドキュメント](https://docs.kernel.org/networking/bridge.html)
- [packet(7) — Linux リンク層ソケット](https://www.man7.org/linux/man-pages/man7/packet.7.html)
- [socket(7) — Linux ソケットインターフェース](https://www.man7.org/linux/man-pages/man7/socket.7.html)
- [RFC 826 — ARP](https://www.rfc-editor.org/rfc/rfc826.html)
- [RFC 791 — IPv4](https://www.rfc-editor.org/info/rfc791/)
- [RFC 9293 — TCP](https://www.rfc-editor.org/rfc/rfc9293.html)
- [Linux kernel: net/socket.c](https://github.com/torvalds/linux/blob/master/net/socket.c)
- [Linux kernel: veth driver](https://github.com/torvalds/linux/blob/master/drivers/net/veth.c)
- [Linux kernel: bridge subsystem](https://github.com/torvalds/linux/tree/master/net/bridge)

Linux PC 上で以下の man ページを読むと、各コマンドの意味をより厳密に確認できる。

~~~bash
man 7 network_namespaces
man 8 ip-netns
man 4 veth
man 8 ip-link
man 8 bridge
man 7 packet
man 8 ip-address
man 8 ip-route
man 8 ip-neighbour
man 7 tcp
man 2 socket
man 2 socketpair
man 2 bind
man 2 listen
man 2 accept
man 2 connect
man 2 send
man 2 recv
~~~

この資料は学習目的の単純化を含む。すべての Ethernet 規格、カーネル内部構造、ルーティングポリシー、TCP の詳細を網羅するものではない。

検証範囲：掲載した Python コードの構文と、3本の C プログラムを -Wall -Wextra -Werror 付きでコンパイルしたことを確認した。pair.c の親子プロセス間通信、および server.c / client.c の 127.0.0.1 上の TCP 1バイト送受信も実行して成功した。ネットワーク名前空間・veth・bridge・raw Ethernet の実習、ルーター経由の TCP 通信、および Tailscale 実機接続は、作成環境で管理者権限や Netlink が利用できないため未実行である。コード・出力例・構成図は、実習者自身がコマンドで観察して比較するためのものとする。

