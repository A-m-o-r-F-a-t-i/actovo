using System.Text.Json;
using System.Windows;
using System.Windows.Controls;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private sealed record PeerInsertionTarget(string Device, string Identity, string Task, string Conversation, string Thread);
    private sealed record PeerDraft(string Text, string Submission);

    private ExecutionCallRow[] _peerCallRows = [];
    private readonly Dictionary<PeerInsertionTarget, PeerDraft> _peerDrafts = [];
    private readonly Dictionary<PeerInsertionTarget, string> _peerReceipts = [];
    private readonly Dictionary<PeerInsertionTarget, PeerDraft> _peerSubmissions = [];
    private readonly Dictionary<(string Device, string Task, string Conversation), PeerInsertionTarget> _lastPeerSubmission = [];
    private readonly HashSet<PeerInsertionTarget> _peerSending = [];
    private PeerInsertionTarget? _peerInsertionTarget;
    private bool _peerCanSend;
    private string _peerConversationPath = "";
    private ulong _peerCallsBefore;

    private async void PeerTask_Changed(object sender, SelectionChangedEventArgs e)
    {
        if (PeerTasksList.SelectedItem is not PeerTask task) return;
        var scroll = FindVisualChild<System.Windows.Controls.ScrollViewer>(PeerTasksList);
        var offset = scroll?.VerticalOffset ?? 0;
        PeerTasksList.UnselectAll();
        scroll?.ScrollToVerticalOffset(offset);
        if (task.ConversationId.Length == 0)
        {
            DeviceStatus.Text = "该任务没有已关联的对话。";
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
                    throw new InvalidOperationException("请连接任务所属设备。");
                }
            }
            var path = $"/v1/peers/{Escape(task.DeviceId)}/conversations/{Escape(task.ConversationId)}";
            var detail = await _client.DeviceRequestAsync(path, token);
            var identity = Field(detail, "device_id");
            if (task.Identity.Length != 0 && identity.Length != 0 && identity != task.Identity)
                throw new InvalidOperationException("任务所属设备已变化，请刷新任务列表。");
            var calls = await _client.DeviceRequestAsync(path + "/calls", token);
            token.ThrowIfCancellationRequested();
            var thread = Field(detail, "thread_id");
            var canSend = thread.Length != 0 && Field(detail, "task_id") == task.TaskId && IsTrue(detail, "can_insert");
            var target = canSend
                ? new PeerInsertionTarget(task.DeviceId, identity, task.TaskId, task.ConversationId, thread)
                : IsTrue(detail, "can_check_insertion")
                    ? _lastPeerSubmission.GetValueOrDefault((identity.Length == 0 ? task.DeviceId : identity, task.TaskId, task.ConversationId))
                    : null;
            SetPeerComposer(target, canSend);
            _peerConversationPath = path;
            ShowPeerCalls(calls, append: false);
            PeerConversationTitle.Text = Field(detail, "title", task.Title);
            var deviceName = PeerDevicesList.Items.OfType<PeerDevice>().FirstOrDefault(device => device.Id == task.DeviceId)?.Name ?? task.DeviceId;
            var selectedTask = Field(detail, "summary_task_id") == task.TaskId;
            PeerConversationContext.Text = string.Join(" · ", new[] { deviceName, Field(detail, "workspace_name"),
                selectedTask ? ExecutionJson.State(Field(detail, "task_status")) : "" }.Where(value => value.Length > 0));
            var steps = selectedTask ? Rows(detail, "plan").Select(step => $"{ExecutionJson.State(Field(step, "status"))}  {Field(step, "title")}").ToArray() : [];
            PeerPlanSteps.ItemsSource = steps;
            PeerConversationPlan.IsExpanded = false;
            PeerConversationPlan.Visibility = steps.Length == 0 ? Visibility.Collapsed : Visibility.Visible;
            DeviceViews.Visibility = Visibility.Collapsed;
            PeerConversationView.Visibility = Visibility.Visible;
        });
    }

    private void ClosePeerConversation_Click(object sender, RoutedEventArgs e) => ClosePeerConversation();

    private void ClosePeerConversation()
    {
        _deviceRequest?.Cancel();
        SetPeerComposer(null);
        _peerConversationPath = "";
        _peerCallsBefore = 0;
        _peerCallRows = [];
        PeerCallTimeline.ItemsSource = null;
        PeerTasksList.UnselectAll();
        PeerConversationView.Visibility = Visibility.Collapsed;
        DeviceViews.Visibility = Visibility.Visible;
    }

    private void ShowPeerCalls(JsonElement view, bool append)
    {
        var rows = Rows(view, "calls").Select(row => new ExecutionCallRow(JsonSerializer.SerializeToElement(new
        {
            call_id = Field(row, "id"),
            tool_name = Field(row, "tool"),
            title = Field(row, "title"),
            status = Field(row, "status"),
            last_activity_at = Field(row, "updated_at"),
            started_at = Field(row, "started_at"),
            file_mutation = IsTrue(row, "file_mutation"),
            continuation_page = row.TryGetProperty("continuation_page", out var continuation) ? continuation : default(JsonElement?),
            updated_seq = row.TryGetProperty("sequence", out var sequence) ? sequence : default(JsonElement?),
            elapsed_ms = row.TryGetProperty("elapsed_ms", out var elapsed) ? elapsed : default(JsonElement?),
            summary = string.Join(" · ", new[] { Field(row, "server"), Field(row, "tool_route"), Field(row, "outcome") }.Where(value => value.Length > 0)),
        })));
        var current = append ? _peerCallRows : [];
        var supplements = Rows(view, "insertions").Select(row => ExecutionCallRow.FromInsertion(row));
        var byId = current.Concat(rows).Concat(supplements).DistinctBy(row => row.Id).OrderByDescending(row => row.GroupStart).ToArray();
        ExecutionGroups.Assign(byId);
        _peerCallRows = byId;
        var grouped = new System.Windows.Data.ListCollectionView(byId);
        grouped.GroupDescriptions.Add(new System.Windows.Data.PropertyGroupDescription(nameof(ExecutionCallRow.ExecutionGroup)));
        grouped.Filter = MatchesFileEditFilter;
        PeerCallTimeline.ItemsSource = grouped;
        _peerCallsBefore = IsTrue(view, "has_more") && ulong.TryParse(Field(view, "next_before"), out var before) ? before : 0;
        PeerCallsMore.Visibility = _peerCallsBefore > 0 ? Visibility.Visible : Visibility.Collapsed;
    }

    private async void PeerCallsMore_Click(object sender, RoutedEventArgs e)
    {
        if (_peerConversationPath.Length == 0 || _peerCallsBefore == 0) return;
        var path = _peerConversationPath + "/calls?before=" + _peerCallsBefore.ToString(System.Globalization.CultureInfo.InvariantCulture);
        await RunDeviceQueryAsync(async token =>
        {
            var result = await _client.DeviceRequestAsync(path, token);
            token.ThrowIfCancellationRequested();
            ShowPeerCalls(result, append: true);
        });
    }

    private void SetPeerComposer(PeerInsertionTarget? target, bool canSend = false)
    {
        _peerCanSend = canSend;
        if (_peerInsertionTarget == target)
        {
            if (target is not null) UpdatePeerComposer(target);
            return;
        }
        if (_peerInsertionTarget is null) SaveComposerDraft();
        else SavePeerComposerDraft();
        _peerInsertionTarget = target;
        _restoringDraft = true;
        try
        {
            if (target is null)
            {
                WithdrawInsertionButton.Content = "撤回";
                WithdrawInsertionButton.IsEnabled = true;
                PeerInsertionHost.Content = null;
                PeerInsertionHost.Visibility = Visibility.Collapsed;
                LocalInsertionHost.Content = InsertionPanel;
                RestoreComposerDraft();
                UpdateComposerAvailability();
                return;
            }
            LocalInsertionHost.Content = null;
            PeerInsertionHost.Content = InsertionPanel;
            PeerInsertionHost.Visibility = Visibility.Visible;
            InsertionPanel.Visibility = Visibility.Visible;
            InsertionTextBox.Text = _peerDrafts.GetValueOrDefault(target)?.Text ?? "";
        }
        finally { _restoringDraft = false; }
        _imeComposing = false;
        UpdatePeerComposer(target);
    }

    private void SavePeerComposerDraft()
    {
        if (_peerInsertionTarget is not { } target) return;
        var text = InsertionTextBox.Text;
        if (text.Length == 0) _peerDrafts.Remove(target);
        else if (!_peerDrafts.TryGetValue(target, out var draft) || draft.Text != text)
            _peerDrafts[target] = new PeerDraft(text, Guid.NewGuid().ToString("N"));
    }

    private void UpdatePeerComposer(PeerInsertionTarget target)
    {
        WithdrawInsertionButton.Content = "查询状态";
        WithdrawInsertionButton.Visibility = _peerSubmissions.ContainsKey(target) ? Visibility.Visible : Visibility.Collapsed;
        WithdrawInsertionButton.IsEnabled = !_peerSending.Contains(target);
        InsertionTextBox.IsReadOnly = !_peerCanSend;
        var text = InsertionTextBox.Text;
        var tooLong = System.Text.Encoding.UTF8.GetByteCount(text) > InsertionTextLimit;
        SendInsertionButton.IsEnabled = _peerCanSend && !_peerSending.Contains(target) && !string.IsNullOrWhiteSpace(text) && !tooLong;
        InsertionStatus.Text = tooLong ? "补充内容超过 8192 字节，请缩短后发送。" : _peerReceipts.GetValueOrDefault(target, "");
    }

    private async Task SendPeerInsertionAsync(PeerInsertionTarget target)
    {
        if (!_peerCanSend) return;
        SavePeerComposerDraft();
        if (!_peerDrafts.TryGetValue(target, out var draft) || string.IsNullOrWhiteSpace(draft.Text) ||
            System.Text.Encoding.UTF8.GetByteCount(draft.Text) > InsertionTextLimit || !_peerSending.Add(target)) return;
        _peerSubmissions[target] = draft;
        _lastPeerSubmission[(target.Identity.Length == 0 ? target.Device : target.Identity, target.Task, target.Conversation)] = target;
        _peerReceipts[target] = "正在发送";
        UpdatePeerComposer(target);
        try
        {
            var reply = await _client.SubmitPeerInsertionAsync(target.Device, target.Task, target.Conversation, target.Thread,
                draft.Submission, draft.Text, target.Identity, _lifetime.Token);
            ApplyPeerReceipt(target, draft, reply);
        }
        catch (System.Net.Http.HttpRequestException error) when (error.StatusCode is System.Net.HttpStatusCode.Forbidden or
            System.Net.HttpStatusCode.NotFound or System.Net.HttpStatusCode.Conflict or System.Net.HttpStatusCode.BadRequest)
        {
            _peerReceipts[target] = error.StatusCode switch
            {
                System.Net.HttpStatusCode.Forbidden => "没有插入权限",
                System.Net.HttpStatusCode.NotFound => "目标对话已不可用",
                System.Net.HttpStatusCode.Conflict => "目标已变化或暂不接受插入",
                _ => "目标拒绝了本次请求",
            };
        }
        catch (Exception error) when (error is System.Net.Http.HttpRequestException or System.IO.IOException or JsonException or InvalidOperationException or OperationCanceledException)
        {
            _peerReceipts[target] = "发送结果未知";
        }
        finally
        {
            _peerSending.Remove(target);
            if (_peerInsertionTarget == target) UpdatePeerComposer(target);
        }
    }

    private async Task ReadPeerInsertionStatusAsync(PeerInsertionTarget target)
    {
        if (!_peerSubmissions.TryGetValue(target, out var draft) || !_peerSending.Add(target)) return;
        UpdatePeerComposer(target);
        try
        {
            var path = $"/v1/peers/{Escape(target.Device)}/tasks/{Escape(target.Task)}/insertions" +
                $"?conversation_id={Escape(target.Conversation)}&submission_id={Escape(draft.Submission)}&target_device_id={Escape(target.Identity)}";
            var reply = await _client.DeviceRequestAsync(path, _lifetime.Token);
            ApplyPeerReceipt(target, draft, reply);
        }
        finally
        {
            _peerSending.Remove(target);
            if (_peerInsertionTarget == target) UpdatePeerComposer(target);
        }
    }

    private void ApplyPeerReceipt(PeerInsertionTarget target, PeerDraft draft, JsonElement reply)
    {
        if (Field(reply, "insertion_id").Length != 0 && _peerDrafts.GetValueOrDefault(target) == draft)
        {
            _peerDrafts.Remove(target);
            if (_peerInsertionTarget == target) InsertionTextBox.Clear();
        }
        _peerReceipts[target] = Field(reply, "status") switch
        {
            "pending" or "queued" or "reserved" => "已排队",
            "inner_appended" => "已附送，等待接收回执",
            "outer_forwarded" or "delivered" => "已送达",
            "acknowledged" => "已确认接收",
            "expired" => "已过期",
            "cancelled" => "已撤回",
            "target_changed" => "目标已变化",
            "delivery_unknown" => "送达结果未知",
            "not_found" => "未找到发送记录",
            _ => "发送结果未知",
        };
    }
}
