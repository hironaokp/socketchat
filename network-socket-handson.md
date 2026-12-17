# ネットワークとソケット通信のしくみ — Linux ハンズオン

MAC アドレスから TCP ソケットまで、実際にコマンドを実行しながら理解するためのノート。

## 学習の目標

最終的には、C 言語で次のコードを実行したとき、カーネル内部とネットワーク上で何が起きているのかを自分で説明できるようになることを目指す。

```c
int fd = socket(AF_INET, SOCK_STREAM, 0);
/* 接続を確立する処理 */
send(fd, "A", 1, 0);
```

途中の概念が理解できなければ、先に進まず、コマンドの結果と図を照らし合わせること。特に IP アドレス、ポート番号、MAC アドレス、ファイルディスクリプタはそれぞれ別のものとして理解する。

## 目次

1. [まず実機を観察する](#1-まず実機を観察する)
2. [Ethernet と MAC アドレス](#2-ethernet-と-mac-アドレス)
3. [仮想 LAN を作る](#3-仮想-lan-を作る)
4. [IP を使わずに Ethernet フレームを送る](#4-ip-を使わずに-ethernet-フレームを送る)
5. [IPv4 アドレスとネットワーク部](#5-ipv4-アドレスとネットワーク部)
6. [ARP と同一 LAN 内の IP 通信](#6-arp-と同一-lan-内の-ip-通信)
7. [ルーターとルーティングテーブル](#7-ルーターとルーティングテーブル)
8. [ルーターを経由するパケットの観察](#8-ルーターを経由するパケットの観察)
9. [TCP とポート番号](#9-tcp-とポート番号)
10. [TCP ソケットを C 言語から操作する](#10-tcp-ソケットを-c-言語から操作する)
11. [システムコールとパケットを観察する](#11-システムコールとパケットを観察する)
12. [別のマシンと Tailscale で通信する](#12-別のマシンと-tailscale-で通信する)
13. [後片付け](#13-後片付け)
14. [復習問題と参考資料](#14-復習問題と参考資料)

---

## 0. 実習環境

Ubuntu、Debian、Raspberry Pi OS などの Linux を想定する。Linux のネットワーク名前空間（network namespace）を使える環境と、管理者権限（sudo）が必要な箇所がある。WSL2 やコンテナでは、環境によって一部の仮想ネットワーク機能が使えないことがある。その場合は通常の Linux PC、Raspberry Pi、Linux VM を使用する。

不足している場合のみ、次のツールをインストールする。既存のパッケージや設定を削除する必要はない。

```bash
sudo apt update
sudo apt install iproute2 iputils-ping tcpdump python3 build-essential strace netcat-openbsd
```

| コマンド | 役割 |
|---|---|
| ip | インターフェース、IP アドレス、経路などの表示・設定 |
| bridge | Linux bridge のポートや MAC アドレス学習情報を表示 |
| ping | ICMP によって疎通を確認 |
| tcpdump | フレーム・パケットを観察 |
| ss | ソケットの状態を確認 |
| nc | TCP クライアントなどとして動作 |
| strace | プロセスが実行するシステムコールを観察 |
| cc | C コンパイラ |

この教材中の IP/MAC アドレス、ポート番号、出力例は実習用である。実際の出力の並び、PID、ポート番号、時刻、バイト数などが異なることはある。

検証範囲：第10章の C プログラムは警告をエラー扱いにしたコンパイルと、127.0.0.1 での1バイト送受信に成功した。管理者権限・ネットワーク名前空間を必要とする実験や Tailscale の実機接続は、作成環境の権限制約により未実行。

**安全上の前提：** 第3〜11章の設定変更は、後述する sklab- で始まる実習専用の仮想機器に限る。普段使う eth0、wlan0、Wi-Fi、SSH、ルーターの設定は変更しない。実機のインターフェース名を実習用コマンドに置き換えて実行しないこと。

---

## 1. まず実機を観察する

まだ何も設定しない。Linux PC 上で実行する。

```bash
ip -br link
ip -br addr
```

出力例：

```text
lo               UNKNOWN        127.0.0.1/8
enp3s0           UP             192.168.1.52/24
wlp2s0           DOWN
```

- lo：ループバック（自分自身との通信に使用する仮想インターフェース）。
- enp3s0：Ethernet NIC の例。
- wlp2s0：無線 LAN NIC の例。

インターフェースとは、OS がネットワークとデータをやり取りするときの論理的な接続点。物理 NIC に対応するものも、仮想的なものもある。

```bash
ip link show
```

例えば次の行を探す。

```text
link/ether 12:34:56:78:9a:bc
```

これが Ethernet インターフェースの MAC アドレスの表示例。48ビット（6バイト）の値である。

> 確認：MAC アドレスと IP アドレスは同じ行・同じ形式で表示されているだろうか。片方だけ設定されたインターフェースはあるだろうか。

ここではまだ IP アドレスの意味を完全に理解していなくても構わない。

---

## 2. Ethernet と MAC アドレス

### 2.1 物理的に何が起きているか

二台のコンピュータを Ethernet ケーブルで接続すると、NIC が信号を送受信できる。

```text
PC ── NIC ── LAN cable ── NIC ── PC
```

ただし、電気信号によって通信するだけでは、データの境界や宛先を判断できない。そこで Ethernet という共通規格を使う。

Ethernet では、送信元と宛先の MAC アドレスなどを含むデータ単位（フレーム）を転送する。

```text
+-----------------+------------+-----------+---------+-----+
| Destination MAC | Source MAC | EtherType | Payload | FCS |
| 6 bytes         | 6 bytes    | 2 bytes   | ...     | 4 B |
+-----------------+------------+-----------+---------+-----+
```

これは通常のタグなし Ethernet II フレームの概略。物理線上には同期用の情報もあるが、ここでは省略している。FCS は誤り検出用であり、通常の NIC ではハードウェアが扱う。tcpdump では FCS が見えない場合が多い。

EtherType はフレーム内のデータが何のプロトコルかを表す。例えば IPv4 は 0x0800、ARP は 0x0806。

### 2.2 スイッチ

複数台を接続する際はスイッチを使う。

```text
PC A ─┐
      ├── Switch
PC C ─┤
      │
PC D ─┘
```

スイッチはフレームを受信すると、送信元 MAC アドレスと受信した接続口の対応を学習する。その対応表（FDB: Forwarding Database）から宛先 MAC の接続口を検索する。

- 宛先が分かれば、その接続口へ転送する。
- 宛先の接続口をまだ学習していなければ、原則として受信口以外の同じ LAN の接続口に転送する。
- ブロードキャスト宛先 ff:ff:ff:ff:ff:ff は、その LAN の機器に広く送る。

この時点で IP は必須ではない。次章では IP を設定する前に実際の Ethernet フレームを送る。

---

## 3. 仮想 LAN を作る

### 3.1 Linux の中に別々のマシンを再現する

Linux の network namespace は、同じカーネルを使いながらも、ネットワークインターフェース、経路、近隣テーブル、ソケットなどを分離して管理する仕組みである。仮想マシンを複数台用意しなくても実験できる。

さらに veth（virtual Ethernet pair）を作ると、二つの端が仮想 LAN ケーブルのようにつながる。一方に送信した Ethernet フレームは、もう一方で受信される。Linux bridge は Ethernet スイッチのように動作する。

最初に作る実習環境：

```text
sklab-a (namespace)              sklab-c (namespace)
eth0 ── veth ─── sklab-br1 ─── veth ── eth0
                  Linux bridge
```

あとでこの LAN にルーターを接続する。

### 3.2 事前確認

次のコマンドで sklab- という名前が使われていないことを確認する。

```bash
sudo ip netns list
ip -br link
```

もし既に sklab- で始まる名前の機器や名前空間がある場合、以前の実習のものか確認し、無関係なものは削除しない。名前が衝突する場合は以下をそのまま実行しない。

### 3.3 仮想機器を作成する

```bash
sudo ip netns add sklab-a
sudo ip netns add sklab-c

sudo ip link add sklab-br1 type bridge
sudo ip link set sklab-br1 up
```

次のシェル関数を同じ Bash ターミナルで定義する。これは veth を作り、一方を指定の名前空間に移動し、もう一方を指定のスイッチに接続する処理をまとめたもの。後の章でも使う。

```bash
attach() {
    local ns="$1" host="$2" peer="$3" br="$4" mac="$5"
    sudo ip link add "$host" type veth peer name "$peer" || return
    sudo ip link set "$peer" netns "$ns" || return
    sudo ip -n "$ns" link set "$peer" name eth0 || return
    sudo ip -n "$ns" link set eth0 address "$mac" || return
    sudo ip link set "$host" master "$br" || return
    sudo ip link set "$host" up || return
    sudo ip -n "$ns" link set lo up || return
    sudo ip -n "$ns" link set eth0 up
}
```

```bash
attach sklab-a sklab-va sklab-pa sklab-br1 02:00:00:00:00:0a
attach sklab-c sklab-vc sklab-pc sklab-br1 02:00:00:00:00:0c
```

エラーが出た場合は、そのまま次に進まず原因を確認する。環境で network namespace や bridge が禁止されている場合、Linux VM などを使用する。

### 3.4 観察

```bash
sudo ip -n sklab-a -br link
sudo ip -n sklab-c -br link
sudo ip -n sklab-a -4 addr show dev eth0
bridge link
```

a の eth0 と c の eth0 は名前こそ同じだが、別のネットワーク名前空間にある異なるインターフェース。

eth0 にはまだ IPv4 アドレスを割り当てていない。環境により IPv6 のリンクローカルアドレスが自動生成されることはあるが、今回の IPv4 実習とは無関係である。

---

## 4. IP を使わずに Ethernet フレームを送る

ここが最初の本格的な実験。IP アドレスのない接続点同士で、Ethernet のフレームが実際に通信できることを確かめる。

### 4.1 受信側で待つ

ターミナル1：

```bash
sudo ip netns exec sklab-c tcpdump -i eth0 -e -nn -XX -c 1 'ether proto 0x88b5'
```

- -i eth0：観察対象インターフェース
- -e：Ethernet ヘッダを表示
- -nn：アドレスやポートの名前解決をしない
- -XX：リンク層ヘッダを含むバイト列と ASCII を表示
- -c 1：1フレームを捕まえたら終了

### 4.2 生の Ethernet フレームを送信する

ターミナル2：

```bash
sudo ip netns exec sklab-a python3 - <<'PY'
import socket

dst = bytes.fromhex("02000000000c")
src = bytes.fromhex("02000000000a")
ether_type = bytes.fromhex("88b5")  # 実験用 EtherType
payload = b"HELLO AT L2".ljust(46, b"\x00")

frame = dst + src + ether_type + payload

with socket.socket(socket.AF_PACKET, socket.SOCK_RAW,
                   socket.htons(0x88b5)) as s:
    s.bind(("eth0", 0))
    print("Sent bytes:", s.send(frame))
PY
```

このコードは隔離した仮想 Ethernet にだけ送信する。AF_PACKET は Linux のリンク層ソケットであり、ここでのデータは TCP/IP パケットではない。自分で MAC アドレスと EtherType を用意している。

### 4.3 観察する

ターミナル1に、送信元 ...:0a、宛先 ...:0c、EtherType 0x88b5、文字列 HELLO AT L2 が表示されれば成功。

```bash
bridge fdb show br sklab-br1
```

送信元 MAC がスイッチ側の接続口 sklab-va と関連付けられていないか探す。FDB は時間経過でエントリが消えることがあり、ホストや bridge 自身のエントリも表示される。

**考えること**

- IP アドレスを一度も設定していないのに、なぜ送信できたのか？
- スイッチが調べたのは MAC アドレスか、それとも IP アドレスか？
- 送信された 60 バイトには、どのような情報が含まれていたか？

ここから分かるのは、Ethernet がすでに一つの通信手段を提供していること。IP はこの上の層として導入される。

---

## 5. IPv4 アドレスとネットワーク部

### 5.1 IPv4 アドレスの実体

IPv4 アドレスは32ビットの数値。例えば 192.168.10.10 は次のように表せる。

```text
  192      168       10       10
11000000 10101000 00001010 00001010
|<------ network ------->|<-host->|
```

ただし、上の区切りは /24 を指定した場合に限る。

- /24：最初の24ビットがネットワーク部、残り8ビットがホスト部。
- /16：最初の16ビットがネットワーク部、残り16ビットがホスト部。

/24 のサブネットマスクは 255.255.255.0 である。

```text
IP address:    192.168.10.10
Subnet mask:   255.255.255.0
Bitwise AND:   192.168.10.0
```

プログラムでも計算してみる。

```bash
python3 - <<'PY'
import ipaddress

ip = ipaddress.IPv4Interface("192.168.10.10/24")
print("IP:      ", ip.ip)
print("Mask:    ", ip.netmask)
print("Network: ", ip.network)
print("Broadcast:", ip.network.broadcast_address)
print("Binary:  ", format(int(ip.ip), "032b"))
PY
```

期待するネットワークは 192.168.10.0/24。通常の /24 では .0 がネットワークアドレス、.255 がブロードキャストアドレスで、.1〜.254 が一般のホスト用アドレスとなる。

### 5.2 仮想 LAN に IPv4 アドレスを割り当てる

```bash
sudo ip -n sklab-a addr add 192.168.10.10/24 dev eth0
sudo ip -n sklab-c addr add 192.168.10.20/24 dev eth0

sudo ip -n sklab-a -br addr
sudo ip -n sklab-a route
```

期待する経路：

```text
192.168.10.0/24 dev eth0 proto kernel scope link src 192.168.10.10
```

IP アドレスとプレフィックス長を設定すると、通常は Linux が直接接続されたネットワークへの経路を登録する。この段階でまだルーターはいない。

### 5.3 何を識別するのか

IP アドレスはネットワーク上の論理的な通信先を表現する。通常、IP アドレスはネットワークインターフェースに割り当てられる。一台の PC が複数の IP アドレスを持つこともある。

MAC アドレスだけでは、アドレスの値からネットワークの所属を一般には推定できない。IP アドレスはネットワークプレフィックスに基づいて経路をまとめられるため、複数のネットワークの間でパケットを配送する際に有用である。

---

## 6. ARP と同一 LAN 内の IP 通信

a から c へ IP パケットを送るとする。

```text
a                               c
192.168.10.10   ── Ethernet ──  192.168.10.20
MAC ...:0a                     MAC ...:0c
```

a のカーネルは宛先が 192.168.10.0/24 に属しているので、eth0 から直接送れると判断する。しかし Ethernet フレームには宛先 MAC が必要である。

この対応付けに ARP（Address Resolution Protocol）を使う。

### 6.1 ARP と ping を観察する

ターミナル1：

```bash
sudo ip netns exec sklab-a tcpdump -i eth0 -e -nn 'arp or icmp'
```

ターミナル2：

```bash
sudo ip -n sklab-a neigh flush dev eth0
sudo ip netns exec sklab-a ping -c 2 192.168.10.20
sudo ip -n sklab-a neigh show
```

キャッシュを消しているのは sklab-a の仮想 eth0 だけ。通常の実機の近隣テーブルは変更していない。

tcpdump の概略（書式は環境によって異なる）：

```text
MAC ...:0a > ff:ff:ff:ff:ff:ff, ARP who-has 192.168.10.20 tell 192.168.10.10
MAC ...:0c > MAC ...:0a, ARP reply 192.168.10.20 is-at ...:0c
MAC ...:0a > MAC ...:0c, IPv4 192.168.10.10 > 192.168.10.20: ICMP echo request
MAC ...:0c > MAC ...:0a, IPv4 192.168.10.20 > 192.168.10.10: ICMP echo reply
```

読み方：

1. ARP Request はブロードキャストで問いかける。
2. c が IP アドレスと MAC アドレスの対応を答える。
3. a はその対応を近隣テーブルに保存する。
4. ping は ICMP を使った IPv4 パケットを送信し、応答を受け取る。

ping を続けてもう一度実行すると、キャッシュが有効な限り ARP が省略されることがある。

近隣テーブル：

```text
192.168.10.20 dev eth0 lladdr 02:00:00:00:00:0c REACHABLE
```

REACHABLE は状態表示の一例。STALE などの場合もある。

ターミナル1は Ctrl-C で止める。

### 6.2 スイッチと OS の表は違う

```bash
bridge fdb show br sklab-br1
sudo ip -n sklab-a neigh show
sudo ip -n sklab-a route
```

| テーブル | 対応付け |
|---|---|
| スイッチの FDB | MAC アドレス → 接続口 |
| IP の近隣テーブル | 次の転送先の IP アドレス → MAC アドレス |
| ルーティングテーブル | 宛先 IP プレフィックス → 出力インターフェース、必要なら次ホップ |

三つは別の仕組みであり、混同しない。

---

## 7. ルーターとルーティングテーブル

### 7.1 二つの LAN を用意する

ここから別ネットワークを追加する。完成形は次のとおり。

```text
LAN 1: 192.168.10.0/24            LAN 2: 192.168.20.0/24

a .10 ─┐
       ├─ sklab-br1 ── eth0 [r] eth1 ── sklab-br2 ── b .10
c .20 ─┘                .10.1    .20.1
```

r は二つの LAN に属する名前空間。これをルーターとして使用する。

同じ Bash ターミナル（attach 関数が定義済み）で以下を実行する。

```bash
sudo ip netns add sklab-b
sudo ip netns add sklab-r

sudo ip link add sklab-br2 type bridge
sudo ip link set sklab-br2 up

attach sklab-b sklab-vb sklab-pb sklab-br2 02:00:00:00:00:0b
attach sklab-r sklab-vr0 sklab-pr0 sklab-br1 02:00:00:00:00:a1
```

r の二つ目のインターフェースは eth1 とするため、個別に接続する。

```bash
sudo ip link add sklab-vr1 type veth peer name sklab-pr1
sudo ip link set sklab-pr1 netns sklab-r
sudo ip -n sklab-r link set sklab-pr1 name eth1
sudo ip -n sklab-r link set eth1 address 02:00:00:00:00:b1
sudo ip link set sklab-vr1 master sklab-br2
sudo ip link set sklab-vr1 up
sudo ip -n sklab-r link set eth1 up
```

```bash
sudo ip -n sklab-r addr add 192.168.10.1/24 dev eth0
sudo ip -n sklab-r addr add 192.168.20.1/24 dev eth1
sudo ip -n sklab-b addr add 192.168.20.10/24 dev eth0
```

### 7.2 ルーティングテーブルを観察する

```bash
sudo ip -n sklab-r -br addr
sudo ip -n sklab-r route
sudo ip -n sklab-a route
sudo ip -n sklab-b route
```

r の経路は二つ：

```text
192.168.10.0/24 dev eth0 ...
192.168.20.0/24 dev eth1 ...
```

r は両方に直接接続されている。一方、a は LAN 1 への経路しか知らない。

```bash
sudo ip -n sklab-a route get 192.168.10.20
sudo ip -n sklab-a route get 192.168.20.10
```

前者は eth0 から直接送信できる。後者は、まだ経路がなければ Network is unreachable などになる。

### 7.3 a と b にデフォルトルートを設定する

直接接続されたネットワーク以外への通信をルーターに任せるようにする。

```bash
sudo ip -n sklab-a route add default via 192.168.10.1
sudo ip -n sklab-b route add default via 192.168.20.1

sudo ip -n sklab-a route get 192.168.20.10
```

結果例：

```text
192.168.20.10 via 192.168.10.1 dev eth0 src 192.168.10.10
```

ここで via は最終宛先ではなく、次にパケットを渡す機器（次ホップ）を意味する。

ルーティングテーブルは PC にも存在する。ルーター専用のものではない。

### 7.4 カーネルに IPv4 転送を許可する

r の IP パケット転送を有効にする。

```bash
sudo ip netns exec sklab-r sysctl -w net.ipv4.ip_forward=1
```

この設定は sklab-r の名前空間内のみ。普段の PC のネットワーク転送設定は変更しない。

```bash
sudo ip netns exec sklab-a ping -c 2 192.168.20.10
```

a から b へ ping が成功すれば、ネットワーク間通信ができた。NAT は設定していない。両方の LAN に別の IP プレフィックスがあり、戻り道も設定されているからである。

### 7.5 経路は誰が設定するのか

- 直接接続された経路：通常、IP 設定に伴ってカーネルが追加。
- 静的経路：人間やネットワーク設定ソフトウェアが追加。
- 動的経路：ルーティングデーモンが経路情報を交換し、カーネルの経路表を更新。

配送時はカーネルが対応する経路を検索する。通常、候補の中で最も具体的な（長い）プレフィックスを優先する。default は /0 であり、他に適切な経路がない場合の経路である。

---

## 8. ルーターを経由するパケットの観察

この章の目的は、MAC アドレスと IP アドレスの役割の違いを観察すること。

### 8.1 同時に二箇所でキャプチャ

ターミナル1：

```bash
sudo ip netns exec sklab-r tcpdump -i eth0 -e -nn -v -c 2 icmp
```

ターミナル2：

```bash
sudo ip netns exec sklab-r tcpdump -i eth1 -e -nn -v -c 2 icmp
```

ターミナル3：

```bash
sudo ip netns exec sklab-a ping -c 1 192.168.20.10
```

### 8.2 Echo request の内容を比べる

| フィールド | r の eth0 で受信 | r の eth1 から送信 |
|---|---|---|
| 送信元 MAC | a (...:0a) | r の eth1 (...:b1) |
| 宛先 MAC | r の eth0 (...:a1) | b (...:0b) |
| 送信元 IPv4 | 192.168.10.10 | 192.168.10.10 |
| 宛先 IPv4 | 192.168.20.10 | 192.168.20.10 |

今回は NAT を行っていないので、送信元 IP と宛先 IP は維持される。ただし IPv4 パケットの TTL（中継可能な回数を制限するフィールド）はルーターで1減り、IPv4 ヘッダのチェックサムも更新される。tcpdump の ttl を比較してみよう。

```text
LAN 1: [MAC a → r/eth0][IP a → b][Data]
                      ↓ r が IP を転送
LAN 2: [MAC r/eth1 → b][IP a → b][Data]
```

つまり MAC アドレスは**そのリンク上の次の受け渡し先**を示す。IP アドレスは**ネットワークをまたぐ配送先**を示す。

### 8.3 ARP は何を調べたか

```bash
sudo ip -n sklab-a neigh show
sudo ip -n sklab-r neigh show
sudo ip -n sklab-b neigh show
```

a は遠くの b の MAC アドレスではなく、通常は次ホップ r の eth0 の MAC アドレスを知っている。r は LAN 2 側で b の MAC アドレスを知っている。

ここが、同一 LAN 内の通信との違い。

---

## 9. TCP とポート番号

### 9.1 IP だけでは不足するもの

IP の役割はパケット配送。IP 自体は、すべてのデータが届くこと、順序が保たれること、重複がないことを保証しない。

さらに、到着したパケットを受信ホストのどの通信端点に渡すかという問題がある。

TCP（Transmission Control Protocol）は IP の上に位置し、アプリケーションに信頼性のある双方向のバイトストリームを提供する。ただし通信障害が続けば接続が失敗することもある。

### 9.2 ポート番号

TCP ヘッダにある送信元ポートと宛先ポートはそれぞれ16ビットの値。Linux は IP アドレスやポート番号などを使って、対応するソケットを検索する。

```text
a (client)                        b (server)
192.168.10.10:48231  ←─ TCP ─→  192.168.20.10:5000
```

ポート5000はソケットに関連付けられた論理的な番号で、物理的な端子ではない。クライアントのポート48231は例であり、通常 OS が空いているポートを選ぶ。

TCP 接続は基本的に送信元 IP、送信元ポート、宛先 IP、宛先ポートの4つ組で識別されるため、同一サーバーポートで複数のクライアントとの接続を区別できる。

### 9.3 TCP 接続を確立する

通常の TCP 接続は、クライアントとサーバー両側の TCP 実装による次のやり取りから始まる。

```text
Client                         Server
   |                             |
   | -------- SYN -------------> |
   | <------- SYN + ACK -------- |
   | -------- ACK -------------> |
   |                             |
   |       ESTABLISHED           |
```

これが3ウェイハンドシェイク。アプリケーションは通常 connect() や accept() で利用し、直接 SYN を組み立てない。

### 9.4 データを届ける仕組み

TCP はバイト列にシーケンス番号を付けて管理し、受信側は ACK（次に期待するシーケンス番号）を返す。送信側は失われたデータの再送などを行う。

例えば、TCP のデータ部分の最初のバイトの番号が1000で、3バイトを送った場合：

```text
送信: seq=1000, data="ABC"
受信: ack=1003
```

ACK は受信側TCPがデータを受け取ったことを示すが、受信アプリケーションがその文字を処理したことまで保証するわけではない。

TCP はメッセージの境界を保存しない。send() で3回書いたデータを recv() が1回で受け取ることもある。チャットでは改行や長さフィールドなどを自分で定義する必要がある。

---

## 10. TCP ソケットを C 言語から操作する

### 10.1 ソケットの実体

ソケットはプロセス間通信の端点としてカーネルが管理するオブジェクトである。

```text
User process
  int fd
     ↓ system calls
Kernel
  File descriptor table → struct file → struct socket
                                           ↓
                                  TCP-specific state
                                  queues / addresses
```

Linux では struct socket、struct sock、TCP 固有の構造体などが使われる。図は関係を単純化したもので、実装詳細そのものではない。

socket(AF_INET, SOCK_STREAM, 0) を呼び出すと、IPv4 の TCP ストリームソケットを作る。カーネルは管理情報を初期化し、それに対応するファイルディスクリプタを返す。この時点で通常はパケットは送られない。

### 10.2 server.c

実習用ディレクトリを作り、次のコードを server.c というファイル名で保存する。実際のアドレスを引数として渡せるようにしている。

```bash
mkdir -p ~/socket-lab
cd ~/socket-lab
```

```c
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
    struct sockaddr_in addr = {0};
    char c;
    ssize_t n;
    int sfd, cfd;

    if (argc != 2) {
        fprintf(stderr, "Usage: %s BIND_IP\n", argv[0]);
        return EXIT_FAILURE;
    }

    sfd = socket(AF_INET, SOCK_STREAM, 0);
    if (sfd < 0)
        die("socket");

    addr.sin_family = AF_INET;
    addr.sin_port = htons(PORT);

    if (inet_pton(AF_INET, argv[1], &addr.sin_addr) != 1) {
        fprintf(stderr, "Invalid IPv4 address\n");
        return EXIT_FAILURE;
    }

    if (bind(sfd, (struct sockaddr *)&addr, sizeof(addr)) < 0)
        die("bind");

    if (listen(sfd, 5) < 0)
        die("listen");

    printf("Listening on %s:%d\n", argv[1], PORT);
    fflush(stdout);

    cfd = accept(sfd, NULL, NULL);
    if (cfd < 0)
        die("accept");

    n = recv(cfd, &c, 1, 0);

    if (n < 0)
        die("recv");

    if (n == 1)
        printf("Received: %c\n", c);
    else
        puts("Peer disconnected before sending a byte.");

    close(cfd);
    close(sfd);

    return EXIT_SUCCESS;
}
```

### 10.3 client.c

```c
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
    struct sockaddr_in addr = {0};
    char c = 'A';
    int fd;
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
        fprintf(stderr, "Did not send one byte\n");
        return EXIT_FAILURE;
    }

    close(fd);
    return EXIT_SUCCESS;
}
```

MSG_NOSIGNAL は Linux の send() フラグで、接続が閉じられているときに SIGPIPE の代わりにエラーを扱えるようにする。ここでは一文字だけ送るので、複数バイトの部分送信処理を省略できる。

コンパイル：

```bash
cc -Wall -Wextra -O2 server.c -o server
cc -Wall -Wextra -O2 client.c -o client
```

### 10.4 まずは同じマシン内で通信する

ターミナル1：

```bash
cd ~/socket-lab
./server 127.0.0.1
```

ターミナル2：

```bash
cd ~/socket-lab
./client 127.0.0.1
```

サーバーに Received: A が表示されれば成功。サーバーは一接続・一バイトを処理して終了する。再実行でポートが使用中の場合、既存のサーバーを終了し、必要なら少し待つか別のポートにそろえて変更する。

### 10.5 それぞれのシステムコールがすること

| 関数 | 起きること |
|---|---|
| socket() | カーネルのソケットとファイルディスクリプタを作る |
| bind() | ローカルの IP アドレスとポート番号を関連付ける |
| listen() | TCP 接続要求を受け付ける状態に移行する |
| accept() | 確立された接続を受け取り、通信用の新しい fd を得る |
| connect() | 接続相手を設定し、通常はTCP接続を確立する |
| send() | ユーザー空間からカーネルへデータを渡す |
| recv() | 受信データをカーネルからユーザー空間へ取り出す |
| close() | fd への参照を閉じる。ここでは最後の参照なので通信終了処理につながる |

サーバーには二つのソケットがある。sfd は待ち受けソケット、cfd はクライアントとの接続済みソケット。

htons(5000) は16ビットの整数をネットワークバイトオーダー（ビッグエンディアン）へ変換する。5000 は 0x1388 であり、TCP ヘッダの宛先ポートでは 13 88 の順で並ぶ。

### 10.6 本当に何がブロックしているのか

サーバーだけを起動した状態では通常 accept() が接続を待っている。クライアントが接続して何も送信しなければ、今度は recv() がデータを待つ。

netcat でも確かめられる。

```bash
./server 127.0.0.1
```

別ターミナル：

```bash
nc 127.0.0.1 5000
```

接続した状態で文字を送るまでサーバーが待機する。普通のターミナルでは Enter によって入力が渡される。nc を終了するには Ctrl-C を使う。

---

## 11. システムコールとパケットを観察する

### 11.1 カーネル内のソケットを観察

サーバーを起動した状態で、別ターミナルから：

```bash
ss -ltn
```

例：

```text
LISTEN 0 5 127.0.0.1:5000 0.0.0.0:*
```

-l は待ち受け中、-t は TCP、-n は数値表示。

```bash
pgrep -x server
```

得られた PID に置き換えて実行する。

```bash
ls -l /proc/PID/fd
```

例えば 3 -> socket:[12345] のような項目が見つかる。3 はそのプロセスのファイルディスクリプタであり、5000 はネットワークで使用するポート番号。二つは別物である。

### 11.2 strace でシステムコールを観察

サーバーを停止してから、以下で再起動する。

```bash
strace -e trace=network ./server 127.0.0.1
```

別ターミナル：

```bash
strace -e trace=network ./client 127.0.0.1
```

出力の中に socket(), bind(), listen(), accept(), connect() などを探す。send() と recv() は libc の実装により sendto() や recvfrom() のシステムコール名として表示されることがある。

C の関数と、実際のカーネルのシステムコールの名前は必ずしも同じではない。

### 11.3 ループバック上の TCP パケットを観察

ターミナル1：

```bash
sudo tcpdump -i lo -nn -X 'tcp port 5000'
```

ターミナル2でサーバー、ターミナル3でクライアントを起動する。

```bash
./server 127.0.0.1
```

```bash
./client 127.0.0.1
```

tcpdump で確認するもの：

- [S]：SYN
- [S.]：SYN + ACK
- [.]：ACK など
- [P.]：PSH + ACK（必ずこのフラグになるわけではない）
- [F.]：FIN + ACK（正常終了時の例）
- データに含まれる文字 A は ASCII 0x41

ACK とデータを同じセグメントに含めたり、終了時のセグメントをまとめたりする場合もあるので、必ず同じパケット数になるわけではない。ループバックや NIC のオフロードにより表示されるチェックサムなどが実際と異なるように見えることもある。

Ctrl-C でキャプチャを止める。

### 11.4 別ネットワークにある仮想マシン間で実行

これまでの仮想ネットワークを利用して、同じ C プログラムを別のネットワーク名前空間で実行する。

ターミナル1：

```bash
sudo ip netns exec sklab-b "$HOME/socket-lab/server" 192.168.20.10
```

ターミナル2：

```bash
sudo ip netns exec sklab-r tcpdump -i eth0 -e -nn -v 'tcp port 5000'
```

ターミナル3：

```bash
sudo ip netns exec sklab-a "$HOME/socket-lab/client" 192.168.20.10
```

b のサーバーが Received: A と表示すれば成功。同じ手順で r の eth1 側も観察してみよう。

重要なのは、C プログラムが MAC アドレス、ARP、ルーティングテーブル、TCP ヘッダの構築を直接実装していないこと。OS カーネルがすべて処理する。

### 11.5 データが移動する全過程

```text
a: Client memory
       ↓ send(fd, &c, 1, 0)
a: Kernel TCP socket
       ↓ TCP header + application data
a: IP (routing, IP header)
       ↓ Ethernet header for next hop
a: eth0
       ↓ Switch LAN 1
r: eth0 → Routing / IP forwarding → eth1
       ↓ Ethernet header for next hop
       ↓ Switch LAN 2
b: eth0
       ↓ IP → TCP → receive queue
b: Kernel TCP socket
       ↓ recv(fd, &c, 1, 0)
b: Server memory
```

通常、送信プロセスが受信プロセスのメモリを直接書き換えることはない。送信・受信側のカーネルがデータの受け渡しを仲介する。具体的なコピー方法やタイミングは最適化やソケットの種類などによって異なる。

---

## 12. 別のマシンと Tailscale で通信する

仮想ネットワーク実習で動いたプログラムを、いよいよ実機に持っていける。

### 12.1 普通の LAN

Raspberry Pi 上で IP を確認する。

```bash
ip -br -4 addr
```

同じ LAN 内で通信を許可したいアドレスを明示して server を起動する。

```bash
./server 192.168.1.20
```

これは例なので Pi の実際の LAN IP に置き換える。

PC 側：

```bash
./client 192.168.1.20
```

### 12.2 Tailscale

Raspberry Pi と PC が互いにアクセス可能な Tailscale ネットワークに参加済みの場合、Pi 側の Tailscale IP を確認する。

```bash
tailscale ip -4
```

表示が例えば 100.64.10.20 なら、Pi：

```bash
./server 100.64.10.20
```

PC：

```bash
./client 100.64.10.20
```

Tailscale 側のアクセス制御が TCP 5000 への接続を許可する必要がある。一般公開用の設定やルーターのポート転送は不要。学習用のサーバーには認証や複数ユーザー管理などを実装していないので、信頼できる接続者だけに限定する。

Linux では Tailscale は一般に tailscale0 などの仮想ネットワークインターフェースと経路を提供する。実際の通信では暗号化されたトンネルを通じてデータを運ぶが、アプリケーションには通常の TCP/IP ソケットとして見える。Tailscale の仮想インターフェースは Ethernet とは限らないため、ARP や Ethernet ヘッダが常に同じように現れるとは考えないこと。

参考確認：

```bash
tailscale status
ip -br addr
ip route get 100.64.10.20
```

Tailscale が未導入の場合は、公式の [Linux インストール手順](https://tailscale.com/docs/install/linux) に従う。構成を理解する段階なので、まず隔離した実験環境で試してから実機へ移動してよい。

### 次の学習目標：チャットサーバーへ

1. 一文字だけでなく連続データを受信するループ。
2. TCP の部分送信・部分受信への対応。
3. 改行や長さを用いたメッセージの境界の決定。
4. poll() などを使った複数クライアントの同時処理。
5. 受信したメッセージを他のクライアントへ中継する。
6. 認証やアクセス制御、異常切断、履歴の管理。

---

## 13. 後片付け

先に tcpdump、サーバー、クライアントなど、実習で起動したプロセスを停止する。名前空間内にプロセスが残っていないか確認する。

```bash
for ns in sklab-a sklab-b sklab-c sklab-r; do
    sudo ip netns pids "$ns"
done
```

PID が残っていたら、該当する実習用ターミナルで終了させる。

作成した実習専用インターフェースと名前空間だけを削除する。

```bash
for dev in sklab-va sklab-vc sklab-vb sklab-vr0 sklab-vr1; do
    sudo ip link show dev "$dev" >/dev/null 2>&1 &&
        sudo ip link delete "$dev"
done

for ns in sklab-a sklab-b sklab-c sklab-r; do
    sudo ip netns list | grep -q "^$ns\( \|$\)" &&
        sudo ip netns delete "$ns"
done

for dev in sklab-br1 sklab-br2; do
    sudo ip link show dev "$dev" >/dev/null 2>&1 &&
        sudo ip link delete "$dev"
done
```

```bash
sudo ip netns list
ip -br link
```

sklab- という名前の実習用機器がなくなっていることを確認する。途中の失敗によって作成された未接続の sklab- peer が残っている場合も、実習で作成したことを確認してから個別に削除する。普段使用するネットワークには触れない。C ソースコードは ~/socket-lab に残しておいてよい。

---

## 14. 復習問題と参考資料

### 14.1 自分で説明できるか

- Ethernet フレームは IP アドレスがなくても送れるのはなぜか。
- スイッチは何を見て転送先を決めるのか。
- MAC アドレスの値だけでネットワークの所属が分かるか。
- /24 の意味は何か。
- ルーティングテーブルと近隣テーブルはどう違うのか。
- 別ネットワークへ送る場合、ARP は最終宛先と次ホップのどちらを調べるか。
- ルーターを通過すると MAC アドレスと IP アドレスはどのように変わるか。
- TCP 接続が確立したとは何か。
- TCP ポート5000と、ファイルディスクリプタ3は何が違うのか。
- socket() を呼んだだけでネットワーク上にパケットが流れるか。
- accept() が返す fd と listen() に渡した fd はなぜ異なるのか。
- TCP ACK は相手のアプリケーションがメッセージを読んだことを意味するか。
- TCP がバイトストリームであることは、チャットのメッセージ管理にどんな影響を与えるのか。

### 14.2 全体の対応関係

| 層・機構 | 主に識別するもの | 実験で用いたもの |
|---|---|---|
| 物理層 | 信号の伝送 | 実機 NIC（仮想 LAN では veth） |
| Ethernet | 同一 LAN 上の通信相手 | MAC / bridge / FDB |
| IP | ネットワーク上の通信先・経路 | IPv4 / ip route |
| ARP | 次ホップ IPv4 と MAC の対応 | ip neigh |
| TCP | 通信端点・接続・バイト列 | ポート / ss / tcpdump |
| Socket API | プロセスからの通信操作 | fd / socket / send / recv |

### 14.3 公式仕様・ソースコード

より厳密に調べたい場合の入口。すべて読んでから実習をする必要はない。

- [RFC 826 — ARP](https://www.rfc-editor.org/rfc/rfc826.html)
- [RFC 791 — Internet Protocol (IPv4)](https://www.rfc-editor.org/info/rfc791/)
- [RFC 9293 — Transmission Control Protocol](https://www.rfc-editor.org/rfc/rfc9293.html)
- [Linux kernel: net/socket.c](https://github.com/torvalds/linux/blob/master/net/socket.c)
- [Linux kernel: net/ipv4/af_inet.c](https://github.com/torvalds/linux/blob/master/net/ipv4/af_inet.c)
- [Linux kernel: include/net/inet_sock.h](https://github.com/torvalds/linux/blob/master/include/net/inet_sock.h)

Linux には、各 API の説明を調べる man コマンドもある。

```bash
man 2 socket
man 2 bind
man 2 listen
man 2 accept
man 2 connect
man 2 send
man 2 recv
man 7 packet
man 7 ip
man 7 tcp
man 8 ip-route
man 8 ip-netns
man 8 bridge
man 8 tcpdump
```

最後にもう一度、send(fd, "A", 1, 0) を眺めてみよう。

この一行は TCP/IP や Ethernet の実装そのものではなく、それらを利用するために OS カーネルへ依頼する操作である。どのようにデータが運ばれるかをコマンドで観察できるようになれば、この教材の目標は達成である。
