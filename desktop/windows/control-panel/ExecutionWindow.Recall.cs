using System.Text.Json;
using System.Windows;
using System.Windows.Controls;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private sealed record RecallItem(string Path, string Label);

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
