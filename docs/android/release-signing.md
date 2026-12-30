# Android 发布签名

## 信任边界

Android CI 候选继续使用临时 debug 身份，用于 lint、JVM、仪器测试和 API 26/33/34/35/37 模拟器验收。候选文件名包含 `test-signed`，只作为发布器输入，不进入 GitHub Release。

公开安装包由 `.github/workflows/release.yml` 从发布标签构建。流程原生构建 Android ARM64 Core，检验归档的 SHA-256，再将它嵌入 APK 的 `assets/actovo-core-arm64.tgz`。`scripts/release/sign-android-release.py` 校验 APK 包名和版本，使用固定发布密钥签名，并再次核对证书指纹与内置 Core。公开文件名为 `ACTOVO-Android-arm64-v<version>.apk`，同时发布 SHA-256 校验文件。

当前发布身份：

| 字段 | 值 |
| --- | --- |
| 密钥别名 | `actovo-android-release` |
| 证书 SHA-256 | `f680937a67584d2c8e491ebbfd79ac8e11513afc9dd793780680ef9fe8d5e8f4` |

证书指纹属于公开身份信息。私钥和密码不得写入仓库、构建日志、Artifact 或 Release。

## GitHub Actions Secrets

仓库 Actions 需要配置以下三个 Secret：

| Secret | 内容 |
| --- | --- |
| `ANDROID_RELEASE_KEYSTORE_B64` | PKCS#12 keystore 的 Base64 文本 |
| `ANDROID_RELEASE_KEYSTORE_PASSWORD` | keystore 密码 |
| `ANDROID_RELEASE_KEY_PASSWORD` | 别名私钥密码 |

主发布流程与已验证构建恢复发布流程都从 Secret 注入签名材料。签名脚本在临时目录中解码 keystore，结束后由临时目录生命周期清理；密码只通过进程环境传给 `apksigner`，不会出现在命令行参数或报告中。

## 旧版已验证构建的输入

从旧版候选报告签名时，发布器要求同时存在：

1. `verification-android.json`，证明测试签名候选通过五个 API 等级和截图/导航验收。
2. 候选 APK 及精确 `.sha256` 旁车文件。
3. `verification-android-release.json`，记录固定证书指纹、公开 APK 摘要和来源候选摘要。
4. 公开 APK 及精确 `.sha256` 旁车文件。
5. 同一提交的 `actovo_linux_arm64.tar.gz` 与原生验证报告，用于核对 APK 内置 Core。

公开签名报告中的 `source_apk` 必须与候选报告完全一致，`bundled_core` 必须绑定 APK 内部资产、Linux ARM64 原始归档名称和 SHA-256。证书指纹、来源摘要、内置 Core 或公开 APK 摘要任一不匹配，发布任务立即失败。GitHub Release 只发布 APK，不再发布 Core 归档、部署清单或分离签名。


## 密钥保管与轮换

至少保留一份离线加密备份，并验证备份可以读取证书指纹。修改 `release-signing.json` 前必须先设计 Android 签名轮换方案并验证升级链；直接替换证书会使现有安装无法覆盖升级。

公开的 v0.0.2 Android APK 使用测试证书。设备首次升级到使用固定发布证书的 v0.0.4 时，需要先备份应用数据，再卸载旧包并安装新包。后续版本沿用同一发布证书即可覆盖升级。
