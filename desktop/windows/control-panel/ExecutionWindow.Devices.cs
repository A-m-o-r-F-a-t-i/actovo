using System.Text.Json;
using System.Windows;
using System.Windows.Controls;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private sealed record PeerDevice(string Id, string Name);
    private sealed record PeerTask(string DeviceId, string ConversationId, string TaskId, string Title, string Label, string Identity, bool FromRecall);
    private sealed record PeerInsertionTarget(string Device, string Task, string Conversation, string Thread);
    private sealed record PeerDraft(string Text, string Submission);
    private sealed record RecallItem(string Path, string Label);

    private readonly Dictionary<PeerInsertionTarget, PeerDraft> _peerDrafts = [];
    private PeerInsertionTarget? _peerInsertionTarget;
    private CancellationTokenSource? _deviceRequest;
    private bool _updatingPeerList;
    private string _peerSnapshot = "", _peerCursor = "", _peerQuery = "";

    private void LocalTasks_Click(object sender, RoutedEventArgs e)
    {
        DeviceArea.Visibility = Visibility.Collapsed;
        LocalTaskArea.Visibility = Visibility.Visible;
        _deviceRequest?.Cancel();
    }

    private async void Devices_Click(object sender, RoutedEventArgs e)
    {
        LocalTaskArea.Visibility = Visibility.Collapsed;
        DeviceArea.Visibility = Visibility.Visible;
        await LoadDevicesAsync();
    }

    private async void DevicesRefresh_Click(object sender, RoutedEventArgs e) => await LoadDevicesAsync();

    private async Task RunDeviceQueryAsync(Func<CancellationToken, Task> operation)
    {
        _deviceRequest?.Cancel();
        using var request = CancellationTokenSource.CreateLinkedTokenSource(_lifetime.Token);
        _deviceRequest = request;
        DeviceStatus.Text = "正在读取";
        try
        {
            await operation(request.Token);
            if (!request.IsCancellationRequested) DeviceStatus.Text = "";
        }
        catch (OperationCanceledException) when (request.IsCancellationRequested) { }
        catch (Exception error) when (error is System.Net.Http.HttpRequestException or System.IO.IOException or JsonException or InvalidOperationException or OperationCanceledException)
        {
            if (!request.IsCancellationRequested)
                DeviceStatus.Text = error is OperationCanceledException ? "连接超时" : error.Message;
        }
        finally
        {
            if (ReferenceEquals(_deviceRequest, request)) _deviceRequest = null;
        }
    }

    private async Task LoadDevicesAsync()
    {
        var previous = (PeerDevicesList.SelectedItem as PeerDevice)?.Id ?? "";
        await RunDeviceQueryAsync(async token =>
        {
            var document = await _client.DeviceRequestAsync("/v1/peers", token);
            token.ThrowIfCancellationRequested();
            var rows = Rows(document, "peers").Select(row => new PeerDevice(Field(row, "id"), Field(row, "display_name", Field(row, "id")))).ToArray();
            PeerDevice[] choices = [new("", "所有设备"), .. rows];
            _updatingPeerList = true;
            PeerDevicesList.ItemsSource = choices;
            PeerDevicesList.SelectedItem = choices.FirstOrDefault(row => row.Id == previous) ?? choices[0];
            _updatingPeerList = false;
            DeviceDirectoryStatus.Text = document.TryGetProperty("enabled", out var enabled) && enabled.ValueKind == JsonValueKind.True
                ? rows.Length == 0 ? "尚未配置远程设备" : "选择设备以读取任务"
                : "设备互联已关闭";
        });
        if (DeviceArea.Visibility == Visibility.Visible) await RefreshDeviceViewAsync();
    }

    private async void DeviceView_Changed(object sender, SelectionChangedEventArgs e)
    {
        if (ReferenceEquals(e.Source, DeviceViews) && DeviceArea?.Visibility == Visibility.Visible) await RefreshDeviceViewAsync();
    }

    private async void PeerDevice_Changed(object sender, SelectionChangedEventArgs e)
    {
        if (!_updatingPeerList && DeviceArea?.Visibility == Visibility.Visible && PeerDevicesList.SelectedItem is PeerDevice) await RefreshDeviceViewAsync();
    }

    private Task RefreshDeviceViewAsync() => DeviceViews.SelectedIndex switch
    {
        1 => LoadPeerSummaryAsync(),
        2 => RunDeviceQueryAsync(async token =>
        {
            var view = await _client.DeviceRequestAsync("/v1/recall/authority", token);
            token.ThrowIfCancellationRequested();
            RecallAuthority.Text = Field(view, "connection") == "disabled" ? "Recall 已关闭"
                : $"{Field(view, "authority_device_name")}   ·   {Field(view, "connection")}   ·   版本 {Field(view, "store_revision")}";
            if (view.TryGetProperty("frozen", out var frozen) && frozen.ValueKind == JsonValueKind.True)
                RecallAuthority.Text += "   ·   只读归档";
        }),
        3 => ReloadRecallInboxAsync(),
        _ => LoadPeerTasksAsync(false)
    };

    private async Task LoadPeerSummaryAsync()
    {
        PeerConnection.Text = "";
        if (PeerDevicesList.SelectedItem is not PeerDevice { Id.Length: > 0 } device) return;
        await RunDeviceQueryAsync(async token =>
        {
            var view = await _client.DeviceRequestAsync($"/v1/peers/{Escape(device.Id)}/summary", token);
            token.ThrowIfCancellationRequested();
            PeerConnection.Text = $"{Field(view, "display_name", device.Name)}\n{Field(view, "platform")} / {Field(view, "architecture")}\nACTOVO {Field(view, "core_version")}\n任务 {Field(view, "task_count")}，进行中 {Field(view, "active_count")}";
        });
    }

    private async void PeerTaskSource_Changed(object sender, RoutedEventArgs e)
    {
        if (DeviceArea?.Visibility == Visibility.Visible) await LoadPeerTasksAsync(false);
    }

    private async void PeerTasksSearch_Click(object sender, RoutedEventArgs e) => await LoadPeerTasksAsync(false);
    private async void PeerTasksMore_Click(object sender, RoutedEventArgs e) => await LoadPeerTasksAsync(true);

    private async Task LoadPeerTasksAsync(bool more)
    {
        if (!more)
        {
            _peerSnapshot = _peerCursor = "";
            PeerTasksMore.Visibility = Visibility.Collapsed;
            PeerTasksList.ItemsSource = null;
            PeerTaskDetail.Clear();
            SetPeerComposer(null);
            PeerCoverage.Text = "";
        }
        if (PeerDevicesList.SelectedItem is not PeerDevice device) return;
        if (!more) _peerQuery = PeerTaskQuery.Text.Trim();
        var query = Escape(_peerQuery);
        var recall = RecallTaskDirectory.IsChecked == true;
        var all = recall || device.Id.Length == 0;
        var route = all
            ? (recall ? "/v1/recall/tasks?limit=50" : "/v1/peer-tasks?limit=50") + (more ? $"&cursor={Escape(_peerCursor)}" : $"&query={query}")
            : $"/v1/peers/{Escape(device.Id)}/tasks?limit=50&query={query}" +
              (more ? $"&snapshot={Escape(_peerSnapshot)}&cursor={Escape(_peerCursor)}" : "");
        await RunDeviceQueryAsync(async token =>
        {
            var response = await _client.DeviceRequestAsync(route, token);
            token.ThrowIfCancellationRequested();
            var localRecall = recall && Field(response, "connection") == "host";
            var view = response;
            if (recall && !response.TryGetProperty("task_directory", out view))
            {
                PeerCoverage.Text = "Recall 已关闭";
                return;
            }
            var rows = Rows(view, "tasks").Select(row =>
            {
                var title = Field(row, "title");
                var source = Field(row, "source_id", device.Id);
                if (localRecall && source == "self") source = "";
                var name = source.Length == 0 ? "本机" : Field(row, "source_name");
                var location = all ? $"   ·   {name}" : "";
                if (Field(row, "freshness") == "cached") location += "   ·   离线缓存";
                return new PeerTask(source, Field(row, "conversation_id"), Field(row, "task_id"), title,
                    $"{title}   ·   {Field(row, "status")}{location}", Field(row, "device_id"), recall);
            });
            if (all)
            {
                var coverage = Rows(view, "coverage").ToArray();
                var count = coverage.Count(row => Field(row, "state") == "completed");
                PeerCoverage.Text = $"{count}/{coverage.Length} 台设备已读完";
                PeerCoverage.ToolTip = string.Join("\n", coverage.Where(row => Field(row, "state") != "completed")
                    .Select(row => Field(row, "source_name") + "  ·  " + (Field(row, "state") switch
                    {
                        "denied" => "无访问权限",
                        "partial" => "部分任务",
                        "cached" => "离线缓存",
                        _ => "暂不可达"
                    })));
            }
            var current = more && PeerTasksList.ItemsSource is IEnumerable<PeerTask> existing ? existing : [];
            PeerTasksList.ItemsSource = current.Concat(rows).ToArray();
            _peerSnapshot = Field(view, "snapshot");
            _peerCursor = Field(view, "next_cursor");
            PeerTasksMore.Visibility = _peerCursor.Length == 0 ? Visibility.Collapsed : Visibility.Visible;
        });
    }

    private async void PeerTask_Changed(object sender, SelectionChangedEventArgs e)
    {
        PeerTaskDetail.Clear();
        SetPeerComposer(null);
        if (PeerTasksList.SelectedItem is not PeerTask task) return;
        if (task.ConversationId.Length == 0)
        {
            PeerTaskDetail.Text = "该任务没有已关联的对话。";
            return;
        }
        if (task.DeviceId.Length == 0)
        {
            LocalTasks_Click(sender, e);
            await GuardAsync(() => SelectObjectAsync(new ExecutionObject { Id = task.ConversationId, Title = task.Title }));
            return;
        }
        await RunDeviceQueryAsync(async token =>
        {
            if (task.FromRecall)
            {
                var registered = PeerDevicesList.Items.OfType<PeerDevice>().Any(device => device.Id == task.DeviceId);
                if (task.DeviceId == "self" || task.Identity.Length == 0 || !registered ||
                    Field(await _client.DeviceRequestAsync($"/v1/peers/{Escape(task.DeviceId)}/summary", token), "device_id") != task.Identity)
                {
                    PeerTaskDetail.Text = "请连接任务所属设备。";
                    return;
                }
            }
            var path = $"/v1/peers/{Escape(task.DeviceId)}/conversations/{Escape(task.ConversationId)}";
            var detail = await _client.DeviceRequestAsync(path, token);
            var calls = await _client.DeviceRequestAsync(path + "/calls", token);
            token.ThrowIfCancellationRequested();
            if (Field(detail, "task_id") == task.TaskId &&
                detail.TryGetProperty("can_insert", out var allowed) && allowed.ValueKind == JsonValueKind.True)
                SetPeerComposer(new PeerInsertionTarget(task.DeviceId, task.TaskId,
                    task.ConversationId, Field(detail, "thread_id")));
            PeerTaskDetail.Text = Field(detail, "title") + "\n\n" +
                string.Join("\n", Rows(calls, "calls").Select(row => $"{Field(row, "tool")}   ·   {Field(row, "status")}"));
        });
    }

    private void SetPeerComposer(PeerInsertionTarget? target)
    {
        if (_peerInsertionTarget is { } previous)
        {
            var draft = PeerComposerText.Text.Trim();
            if (draft.Length == 0) _peerDrafts.Remove(previous);
            else if (!_peerDrafts.TryGetValue(previous, out var saved) || saved.Text != draft)
                _peerDrafts[previous] = new PeerDraft(draft, Guid.NewGuid().ToString("N"));
        }
        _peerInsertionTarget = target;
        PeerComposer.Visibility = target is null ? Visibility.Collapsed : Visibility.Visible;
        PeerComposerText.Text = target is not null && _peerDrafts.TryGetValue(target, out var entry) ? entry.Text : "";
        PeerComposerReceipt.Text = "";
    }

    private async void SendPeerInsertion_Click(object sender, RoutedEventArgs e)
    {
        if (_peerInsertionTarget is not { } target || PeerComposerText.Text.Trim() is not { Length: > 0 } text) return;
        if (!_peerDrafts.TryGetValue(target, out var draft) || draft.Text != text)
            _peerDrafts[target] = draft = new PeerDraft(text, Guid.NewGuid().ToString("N"));
        PeerComposerSend.IsEnabled = false;
        try
        {
            await RunDeviceQueryAsync(async token =>
            {
                var reply = await _client.SubmitPeerInsertionAsync(target.Device, target.Task, target.Conversation, target.Thread,
                    draft.Submission, draft.Text, token);
                token.ThrowIfCancellationRequested();
                _peerDrafts.Remove(target);
                if (_peerInsertionTarget != target) return;
                if (PeerComposerText.Text.Trim() == draft.Text) PeerComposerText.Clear();
                PeerComposerReceipt.Text = "已提交 · " + Field(reply, "status");
            });
        }
        finally
        {
            PeerComposerSend.IsEnabled = true;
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

    private static string Field(JsonElement row, string key, string fallback = "") =>
        row.ValueKind == JsonValueKind.Object && row.TryGetProperty(key, out var value) && value.ValueKind != JsonValueKind.Null
            ? value.ToString() : fallback;

    private static IEnumerable<JsonElement> Rows(JsonElement row, string key) =>
        row.TryGetProperty(key, out var value) && value.ValueKind == JsonValueKind.Array ? value.EnumerateArray().ToArray() : [];
}
