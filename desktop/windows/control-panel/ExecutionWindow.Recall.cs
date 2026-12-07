using System.Text.Json;
using System.Windows;
using System.Windows.Controls;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private sealed record RecallItem(string Path, string Label);
    private JsonElement _editingRecallDraft;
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
        var title = connection == "disabled" ? "Recall 已关闭"
            : $"{Field(view, "authority_device_name")}   ·   版本 {Field(view, "store_revision")}";
        if (IsTrue(view, "frozen")) title += "   ·   只读归档";
        RecallAuthority.Text = title;
        RecallHostActions.Visibility = connection == "host" ? Visibility.Visible : Visibility.Collapsed;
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
        }
        RecallHostSummary.Text = title;
        if (CurrentDeviceView == 2 && RecallDraftToggle.IsChecked == true)
            await LoadRecallDraftsAsync(token);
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
        await RunDeviceQueryAsync(async token =>
        {
            var view = await _client.DeviceRequestAsync("/v1/recall/search?query=" + Escape(RecallQuery.Text.Trim()), token);
            token.ThrowIfCancellationRequested();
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
        await RunDeviceQueryAsync(async token =>
        {
            var view = await _client.DeviceRequestAsync("/v1/recall/entry?path=" + Escape(item.Path), token);
            token.ThrowIfCancellationRequested();
            RecallContent.Text = view.TryGetProperty("entry", out var entry) ? Field(entry, "content") : "";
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
