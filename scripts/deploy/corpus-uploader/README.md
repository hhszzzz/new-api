# Corpus 上传器上线 SOP

以下安装命令以 root 执行，示例部署目录为 `/opt/new-api`。先按实际环境调整
service 中的路径，确认 `/usr/bin/python3`、`age`、`age-keygen` 和已登录的
`BaiduPCS-Go` 可用。使用 rclone 时还需安装并配置 `rclone`。客户端登录配置
必须属于 service 的运行用户，模板默认为 root。

## 1. 离线生成密钥并安装配置

在离线管理环境生成新密钥，已有私钥文件不要覆盖。

```sh
umask 077
age-keygen -o /etc/ccs-corpus-age.key
age-keygen -y /etc/ccs-corpus-age.key
```

将私钥文件安全离线备份并确认可恢复。生产上传器只需第二条命令输出的
`age1...` 公钥，无需保存私钥。丢失私钥将无法解密历史包。

在生产主机安装示例配置，填写 `AGE_KEY` 公钥并逐项检查其余配置。

```sh
cd /opt/new-api
install -m 0600 scripts/deploy/corpus-uploader/ccs-corpus-uploader.conf.example /etc/ccs-corpus-uploader.conf
install -d -m 0700 /data/prompt-audit-corpus /data/prompt-audit-corpus/ready
```

配置完整列出上传器支持的 8 个配置项，同名环境变量优先。无告警脚本时将
`NOTIFY` 留空，避免误以为告警已启用。确保 `CORPUS_ROOT` 与 new-api 的
`corpus_dir` 指向同一目录，容器部署须核对宿主机目录映射和双方读写权限。
`ready` 和 `hot` 包含明文，应限制目录访问。除待导出数据外，磁盘还须为
加密输出预留空间，上传器在剩余空间不足 512 MiB 时拒绝开始加密。

## 2. 停用旧任务并部署新版

先备份数据库并记录现有定时任务，查出旧 `prompt-audit-storage` 及其
`ccs-prompt-audit-*` 上传、清理、导入任务，按实际单元名停用。检查旧 cron
和备份服务是否仍调用旧脚本。等待正在运行的旧任务结束，再继续迁移。

```sh
systemctl list-timers --all | grep -E 'prompt-audit|corpus'
# 将下面的占位符替换为实际存在的旧 timer 名，再执行
systemctl disable --now <旧的-prompt-audit-storage.timer>
```

部署新版 new-api，使用与应用相同的数据库环境变量和数据卷执行迁移。
不要在缺少生产数据库配置的目录下运行 CLI，以免误连默认 SQLite 数据库。

```sh
cd /opt/new-api
./new-api prompt-audit migrate
```

按现有部署流程启动新版应用。需要持续采集时，在内容审查设置中显式启用
`corpus_enabled`，核对 `corpus_dir` 并保存。此开关不会因升级自动开启。

## 3. 导出存量语料

迁移完成后尽快导出，导出期间避免旧数据清理任务删除尚未导出的记录。

```sh
./new-api prompt-audit export-legacy-corpus --out-dir /data/prompt-audit-corpus/ready --pack-mb 256
```

保留成功输出中的 `records`、`packages` 和 `resume_after`，同时保留包的
`.meta.json`。中断后可通过 `--resume-after N` 从已确认连续导出完成的审计
ID 之后继续，输出目录保持不变。`N` 必须替换为已核实的断点。同一请求可能
跨页，不能直接把所有包的 `last_id` 最大值视为安全断点。无法核实覆盖范围时，
先保留已有包和元数据，再从头重新导出，避免跳过记录。

## 4. 手动上传并核对

```sh
python3 scripts/corpus-uploader.py run
python3 scripts/corpus-uploader.py status
```

确认导出命令成功结束，`pending.count` 为 0、`last_error` 为 null，百度网盘
`/ccs-backup/corpus/YYYY-MM/` 已收到对应 `.tar.age` 包。使用 rclone 时检查
配置的目标路径。上传器核对远端文件大小，不会下载回传校验；删除旧存储前，
另行保留导出清单，并在隔离环境使用离线备份的私钥抽样解密检查内容。

上传成功后的明文移入 `hot`，默认最多保留 48 小时、总计 2 GiB，任一上限
先到即清理。不要把本机明文缓存当作长期备份。

## 5. 确认归档后清理旧存储

只有在导出完整、远端加密包和私钥恢复检查通过、`pending` 归零且数据库备份
可用后，才在维护窗口手动执行以下破坏性命令。

```sh
./new-api prompt-audit drop-legacy-storage --confirm
```

当前命令删除 7 张旧存储表，但保留 `prompt_audits` 的旧正文列，并输出
`next_steps`。因此它不会单独完成所有正文空间回收。彻底释放剩余空间需要
按实际数据库版本审查旧列依赖、移除旧正文列并执行适用的表重建或压缩。
PostgreSQL 的 `VACUUM FULL prompt_audits` 会取得排他锁，必须另行安排维护
窗口。保留数据库备份直至回收后的应用和语料读取检查通过。

## 6. 启用新定时任务

```sh
install -m 0644 scripts/deploy/corpus-uploader/ccs-corpus-uploader.service /etc/systemd/system/
install -m 0644 scripts/deploy/corpus-uploader/ccs-corpus-uploader.timer /etc/systemd/system/
systemd-analyze verify /etc/systemd/system/ccs-corpus-uploader.service /etc/systemd/system/ccs-corpus-uploader.timer
systemctl daemon-reload
systemctl enable --now ccs-corpus-uploader.timer
systemctl list-timers --all ccs-corpus-uploader.timer
journalctl -u ccs-corpus-uploader.service -n 50 --no-pager
```

timer 在开机 3 分钟后首次触发，之后每 10 分钟触发。长任务未结束时 systemd
不会启动同一 service 的第二个实例。上线后继续关注 `pending`、磁盘余量和
失败日志，上传失败后下一轮会重试。
