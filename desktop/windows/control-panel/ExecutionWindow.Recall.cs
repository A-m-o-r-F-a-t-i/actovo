using System.Text.Json;
using System.Windows;
using System.Windows.Controls;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private sealed record RecallItem(string Path, string Label);
    private sealed record RecallRestore(string Action, string Path, string Digest, string KeyFile, bool NewAuthority);
    private JsonElement _editingRecallDraft;
    private JsonElement _recallHost;
    private RecallRestore? _verifiedRecallRestore;
    private string _recallCredentialRevision = "";
    private bool _updatingRecallDraftList;

    private async void RecallSection_Changed(object sender, SelectionChangedEventArgs e)
    {
        if (DeviceArea?.Visibility != Visibility.Visible || DeviceViews.SelectedIndex != 2) return;
        _deviceRequest?.Cancel();
        await RefreshDeviceViewAsync();
    }

    private async Task LoadRecallAuthorityAsync(CancellationToken token)
    {
        var view = await _client.DeviceRequestAsync("/v1/recall/authority", token);
        token.ThrowIfCancellationRequested();
        var connection = Field(view, "connection");
        _recallHost = view;
        var title = connection == "disabled" ? "Recall 已关闭"
            : $"{Field(view, "authority_device_name")}   ·   版本 {Field(view, "store_revision")}";
        if (IsTrue(view, "frozen")) title += "   ·   只读归档";
        RecallAuthority.Text = title;
        RecallHostActions.Visibility = connection == "host" ? Visibility.Visible : Visibility.Collapsed;
        RecallTransferExport.Visibility = RecallHostActions.Visibility;
        RecallCredentials.Visibility = RecallHostActions.Visibility;
        RecallRestoreApply.IsEnabled = connection != "host" && _verifiedRecallRestore is not null;
        RecallHostIdentity.Text = connection == "disabled" ? "" :
            $"Authority ID  {Field(view, "authority_id")}\nEpoch  {Field(view, "authority_epoch")}";
        if (view.TryGetProperty("storage", out var storage) &&
            long.TryParse(Field(storage, "storage_bytes"), out var bytes))
        {
            const double mib = 1024 * 1024;
            title += $"\n存储 {bytes / mib:0.0} MiB";
            if (long.TryParse(Field(storage, "max_storage_bytes"), out var limit))
                title += $" / {limit / mib:0.0} MiB";
            if (IsTrue(storage, "near_limit")) title += "   ·   接近容量上限";
            if (storage.TryGetProperty("last_snapshot", out var snapshot) &&
                DateTimeOffset.TryParse(Field(snapshot, "created_at"), out var created))
                title += $"\n最近快照 {created.ToLocalTime():g}";
            if (storage.TryGetProperty("last_backup", out var backup) &&
                DateTimeOffset.TryParse(Field(backup, "created_at"), out var backedUp))
                title += $"\n最近备份 {backedUp.ToLocalTime():g}";
            if (storage.TryGetProperty("embedding_pending", out var pending))
                title += $"\n待语义索引 {pending.GetInt64()} 项";
            if (storage.TryGetProperty("embedding_error", out var failure))
                title += $"\n语义索引：{failure.GetString()}";
        }
        RecallHostSummary.Text = title;
        if (CurrentDeviceView == 2 && RecallDraftToggle.IsChecked == true)
            await LoadRecallDraftsAsync(token);
    }

    private async void RecallCredentials_Opened(object sender, RoutedEventArgs e)
    {
        if (ReferenceEquals(e.OriginalSource, RecallCredentials)) await RunDeviceQueryAsync(LoadRecallCredentialsAsync);
    }

    private void RecallCredentials_Closed(object sender, RoutedEventArgs e)
    {
        if (ReferenceEquals(e.OriginalSource, RecallCredentials)) RecallCredentialResult.Clear();
    }

    private async Task LoadRecallCredentialsAsync(CancellationToken token)
    {
        var result = await _client.DeviceRequestAsync("/v1/recall/credentials", token);
        token.ThrowIfCancellationRequested();
        SetRecallCredentials(result);
        var entries = Rows(result, "recent_access").Take(6).Select(row =>
            $"{Field(row, "credential_id")} · {Field(row, "scope")} · HTTP {Field(row, "status")} · {Field(row, "elapsed_ms")} ms").ToArray();
        RecallCredentialAccess.Text = entries.Length == 0 ? "" : "最近访问\n" + string.Join("\n", entries);
    }

    private void SetRecallCredentials(JsonElement result)
    {
        _recallCredentialRevision = Field(result, "revision");
        var previous = (RecallCredentialList.SelectedItem as RecallItem)?.Path;
        var items = Rows(result, "credentials").Select(row => new RecallItem(Field(row, "id"),
            Field(row, "id") + "   ·   " + string.Join(", ", Rows(row, "scopes").Select(scope => scope.GetString())))).ToArray();
        RecallCredentialList.ItemsSource = items;
        RecallCredentialList.SelectedItem = items.FirstOrDefault(item => item.Path == previous) ?? items.FirstOrDefault();
    }

    private async void RecallCredentialAction_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not System.Windows.Controls.Button { Tag: string action } || !RecallCredentialFields.IsEnabled) return;
        RecallCredentialResult.Clear();
        if (action == "refresh")
        {
            await RunDeviceQueryAsync(LoadRecallCredentialsAsync);
            return;
        }
        var creating = action == "create";
        var id = creating ? RecallCredentialId.Text.Trim() : (RecallCredentialList.SelectedItem as RecallItem)?.Path ?? "";
        if (id.Length == 0 || _recallCredentialRevision.Length == 0)
        {
            RecallCredentialResult.Text = "请填写新客户端 ID 或选择现有凭据";
            return;
        }
        RecallCredentialFields.IsEnabled = false;
        try
        {
            await RunDeviceQueryAsync(async token =>
            {
                var result = await _client.ChangeRecallCredentialAsync(new { action, id, expected_revision = _recallCredentialRevision,
                    scopes = creating ? SplitRecallValues(RecallCredentialScopes.Text) : [],
                    task_sources = creating ? SplitRecallValues(RecallCredentialSources.Text) : [],
                    expires_at = creating ? RecallCredentialExpires.Text.Trim() : "" }, token);
                token.ThrowIfCancellationRequested();
                SetRecallCredentials(result);
                RecallCredentialResult.Text = action == "revoke" ? "凭据已撤销" : "客户端密钥\n" + Field(result, "token");
            });
        }
        finally { RecallCredentialFields.IsEnabled = true; }
    }

    private static string[] SplitRecallValues(string text) => text.Split([',', '，'], StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries);

    private async void RecallHostAction_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not System.Windows.Controls.Button { Tag: string action } || !RecallTransferPanel.IsEnabled) return;
        object request;
        RecallRestore? restore = null;
        switch (action)
        {
            case "backup":
                request = new { action, path = RecallBackupDirectory.Text.Trim(), recipient = RecallBackupRecipient.Text.Trim() };
                break;
            case "freeze":
                _ = ulong.TryParse(Field(_recallHost, "authority_epoch"), out var epoch);
                request = new { action, authority_id = Field(_recallHost, "authority_id"), authority_epoch = epoch };
                break;
            default:
                var source = (RecallRestoreKind.SelectedItem as ComboBoxItem)?.Tag as string ?? "import-transfer";
                var encrypted = source == "restore-backup";
                restore = new RecallRestore(source, RecallRestorePath.Text.Trim(), RecallRestoreDigest.Text.Trim(),
                    encrypted ? RecallRestoreIdentity.Text.Trim() : "", encrypted && RecallRestoreNewAuthority.IsChecked == true);
                if (action == "install" && restore != _verifiedRecallRestore)
                {
                    RecallTransferResult.Text = "请先校验当前恢复来源";
                    return;
                }
                _verifiedRecallRestore = null;
                request = new { action = restore.Action, path = restore.Path, manifest_sha256 = restore.Digest,
                    identity_file = restore.KeyFile, new_authority = restore.NewAuthority, preview = action == "preview" };
                break;
        }
        RecallTransferPanel.IsEnabled = false;
        RecallTransferResult.Clear();
        try
        {
            await RunDeviceQueryAsync(async token =>
            {
                var result = await _client.ManageRecallHostAsync(request, token);
                token.ThrowIfCancellationRequested();
                if (action == "backup")
                {
                    var backup = result.GetProperty("backup");
                    RecallTransferResult.Text = $"{Field(backup, "backup_path")}\nSHA-256  {Field(backup, "manifest_sha256")}";
                    await LoadRecallAuthorityAsync(token);
                }
                else if (action == "freeze")
                {
                    var transfer = result.GetProperty("transfer");
                    RecallTransferResult.Text = $"{Field(result, "snapshot_path")}\nSHA-256  {Field(transfer, "manifest_sha256")}";
                    await LoadRecallAuthorityAsync(token);
                }
                else
                {
                    var snapshot = result.GetProperty("snapshot");
                    var summary = $"{Field(snapshot, "authority_device_name")} · 版本 {Field(snapshot, "store_revision")}\n{Field(snapshot, "created_at")}";
                    if (action == "preview")
                    {
                        _verifiedRecallRestore = restore;
                        RecallTransferResult.Text = "来源已校验\n" + summary;
                    }
                    else RecallTransferResult.Text = "已导入。将本机 Recall 模式设为主机并重启 Core。\n" + summary;
                }
            });
        }
        finally
        {
            RecallTransferPanel.IsEnabled = true;
            RecallRestoreApply.IsEnabled = Field(_recallHost, "connection") != "host" && _verifiedRecallRestore is not null;
        }
    }

    private async void RecallMaintenance_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not System.Windows.Controls.Button { Tag: string action } || !RecallHostActions.IsEnabled) return;
        RecallHostActions.IsEnabled = false;
        RecallMaintenanceStatus.Text = action == "snapshot" ? "正在创建快照" : "正在重建索引";
        var completed = false;
        try
        {
            await RunDeviceQueryAsync(async token =>
            {
                var result = await _client.MaintainRecallAsync(action, token);
                token.ThrowIfCancellationRequested();
                var revision = Field(result, "store_revision");
                completed = true;
                RecallMaintenanceStatus.Text = action == "snapshot" ? $"已创建快照，版本 {revision}" : "索引已重建";
                await LoadRecallAuthorityAsync(token);
            });
        }
        finally
        {
            RecallHostActions.IsEnabled = true;
            if (!completed) RecallMaintenanceStatus.Text = "";
        }
    }

    private async void RecallSearch_Click(object sender, RoutedEventArgs e)
    {
        RecallEntries.ItemsSource = null;
        RecallContent.Clear();
        RecallOfflineStatus.Text = "";
        await RunDeviceQueryAsync(async token =>
        {
            var view = await _client.DeviceRequestAsync("/v1/recall/search?query=" + Escape(RecallQuery.Text.Trim()), token);
            token.ThrowIfCancellationRequested();
            RecallOfflineStatus.Text = Field(view, "connection") == "offline_copy" ? "离线副本 · 仅显示条目信息" : "";
            RecallEntries.ItemsSource = Rows(view, "entries").Select(row => new RecallItem(Field(row, "path"), Field(row, "title") + "   ·   " + Field(row, "scope"))).ToArray();
        });
    }

    private async void RecallDrafts_Click(object sender, RoutedEventArgs e)
    {
        var drafts = RecallDraftToggle.IsChecked == true;
        RecallSearchPanel.Visibility = drafts ? Visibility.Collapsed : Visibility.Visible;
        RecallDraftPanel.Visibility = drafts ? Visibility.Visible : Visibility.Collapsed;
        if (drafts) await RunDeviceQueryAsync(LoadRecallDraftsAsync);
    }

    private async Task LoadRecallDraftsAsync(CancellationToken token)
    {
        var response = await _client.DeviceRequestAsync("/v1/recall/drafts", token);
        token.ThrowIfCancellationRequested();
        var items = Rows(response, "drafts").Select(draft =>
        {
            var entry = draft.GetProperty("entry");
            return new RecallItem(Field(draft, "id"), Field(entry, "title") is { Length: > 0 } title ? title : Field(entry, "path"));
        }).ToArray();
        _updatingRecallDraftList = true;
        try
        {
            RecallDraftList.ItemsSource = items;
            RecallDraftList.SelectedItem = items.FirstOrDefault(item => item.Path == Field(_editingRecallDraft, "id"));
        }
        finally { _updatingRecallDraftList = false; }
    }

    private async void RecallDraft_Changed(object sender, SelectionChangedEventArgs e)
    {
        if (_updatingRecallDraftList || RecallDraftList.SelectedItem is not RecallItem item) return;
        await RunDeviceQueryAsync(async token =>
        {
            var response = await _client.DeviceRequestAsync("/v1/recall/drafts/" + Escape(item.Path), token);
            token.ThrowIfCancellationRequested();
            ShowRecallDraft(response.GetProperty("draft"));
            RecallDraftStatus.Text = "";
        });
    }

    private void NewRecallDraft_Click(object sender, RoutedEventArgs e)
    {
        _deviceRequest?.Cancel();
        RecallDraftList.UnselectAll();
        ShowRecallDraft(default);
        RecallDraftStatus.Text = "";
        RecallDraftPath.Focus();
    }

    private void ShowRecallDraft(JsonElement draft)
    {
        _editingRecallDraft = draft;
        var entry = draft.ValueKind == JsonValueKind.Object ? draft.GetProperty("entry") : default;
        RecallDraftPath.Text = Field(entry, "path");
        RecallDraftTitle.Text = Field(entry, "title");
        RecallDraftBody.Text = Field(entry, "content");
        DiscardRecallDraftButton.IsEnabled = Field(draft, "state") == "local_draft";
    }

    private async void RecallDraftAction_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not System.Windows.Controls.Button { Tag: string action } || !RecallDraftPanel.IsEnabled) return;
        RecallDraftPanel.IsEnabled = false;
        RecallDraftStatus.Text = "";
        try
        {
            await RunDeviceQueryAsync(async token =>
            {
                var id = Field(_editingRecallDraft, "id");
                _ = ulong.TryParse(Field(_editingRecallDraft, "local_revision"), out var version);
                if (action == "discard")
                {
                    await _client.ResolveRecallDraftAsync(id, action, version, token);
                    token.ThrowIfCancellationRequested();
                    ShowRecallDraft(default);
                }
                else
                {
                    Dictionary<string, object?> entry = _editingRecallDraft.ValueKind == JsonValueKind.Object
                        ? _editingRecallDraft.GetProperty("entry").EnumerateObject()
                            .ToDictionary(field => field.Name, field => (object?)field.Value)
                        : new();
                    entry["path"] = RecallDraftPath.Text.Trim();
                    entry["title"] = RecallDraftTitle.Text.Trim();
                    entry["content"] = RecallDraftBody.Text;
                    var saved = await _client.SaveRecallDraftAsync(new { id, expected_local_revision = version, entry }, token);
                    token.ThrowIfCancellationRequested();
                    ShowRecallDraft(saved.GetProperty("draft"));
                    RecallDraftStatus.Text = "本机草稿已保存";
                    if (action == "submit")
                    {
                        id = Field(_editingRecallDraft, "id");
                        if (!ulong.TryParse(Field(_editingRecallDraft, "local_revision"), out version) || version == 0)
                            throw new InvalidOperationException("草稿版本无法读取，请刷新草稿列表。");
                        var committed = await _client.ResolveRecallDraftAsync(id, action, version, token);
                        token.ThrowIfCancellationRequested();
                        RecallDraftStatus.Text = "已提交到 Recall，版本 " + Field(committed.GetProperty("draft"), "store_revision");
                        ShowRecallDraft(default);
                    }
                }
                await LoadRecallDraftsAsync(token);
            });
        }
        finally { RecallDraftPanel.IsEnabled = true; }
    }

    private async void RecallEntry_Changed(object sender, SelectionChangedEventArgs e)
    {
        if (RecallEntries.SelectedItem is not RecallItem item) return;
        RecallContent.Clear();
        await RunDeviceQueryAsync(async token =>
        {
            var view = await _client.DeviceRequestAsync("/v1/recall/entry?path=" + Escape(item.Path), token);
            token.ThrowIfCancellationRequested();
            if (!view.TryGetProperty("entry", out var entry)) return;
            RecallContent.Text = Field(view, "connection") == "offline_copy"
                ? $"离线副本 · 版本 {Field(entry, "revision")}\n{Field(entry, "title", item.Path)}"
                : Field(entry, "content");
        });
    }

    private Task ReloadRecallInboxAsync() => RunDeviceQueryAsync(LoadRecallInboxAsync);

    private async Task LoadRecallInboxAsync(CancellationToken token)
    {
        var view = await _client.DeviceRequestAsync("/v1/recall/inbox", token);
        token.ThrowIfCancellationRequested();
        RecallInbox.ItemsSource = Rows(view, "inbox").Select(row =>
        {
            var draft = row.GetProperty("draft");
            return new RecallItem(Field(row, "id"), Field(draft, "title", Field(draft, "path")));
        }).ToArray();
        RecallCaptureText.Clear();
    }

    private async void RecallCapture_Changed(object sender, SelectionChangedEventArgs e)
    {
        RecallAccept.IsEnabled = RecallDiscard.IsEnabled = false;
        RecallCaptureText.Clear();
        if (RecallInbox.SelectedItem is not RecallItem item) return;
        await RunDeviceQueryAsync(async token =>
        {
            var result = await _client.DeviceRequestAsync("/v1/recall/inbox/" + Escape(item.Path), token);
            token.ThrowIfCancellationRequested();
            var draft = result.GetProperty("capture").GetProperty("draft");
            RecallCaptureText.Text = Field(draft, "path") + "\n\n" + Field(draft, "content");
            var readOnly = result.TryGetProperty("frozen", out var frozen) && frozen.ValueKind == JsonValueKind.True;
            RecallAccept.IsEnabled = RecallDiscard.IsEnabled = !readOnly;
        });
    }

    private async void RecallResolve_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not System.Windows.Controls.Button { Tag: string action } || RecallInbox.SelectedItem is not RecallItem item) return;
        await RunDeviceQueryAsync(async token =>
        {
            await _client.ResolveRecallCaptureAsync(item.Path, action, token);
            await LoadRecallInboxAsync(token);
        });
    }
}
