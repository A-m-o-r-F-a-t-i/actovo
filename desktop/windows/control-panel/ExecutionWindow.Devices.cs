using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using Point = System.Windows.Point;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private const int PeerGraphColumns = 3;
    private const double PeerGraphNodeWidth = 166, PeerGraphNodeHeight = 48, PeerGraphSpacing = 24;
    private const string LocalPeer = "self";
    private sealed record PeerDevice(string Id, string Name, string Platform = "", bool RecallHost = false);
    private sealed record PeerTask(string DeviceId, string ConversationId, string TaskId, string Title, string Label, string Identity, bool FromRecall);
    private sealed record PeerInsertionTarget(string Device, string Task, string Conversation, string Thread);
    private sealed record PeerDraft(string Text, string Submission);
    private sealed record PeerTaskPage(PeerTask[] Tasks, string Query, string Filter, string Snapshot, string Cursor,
        string Coverage, string CoverageDetails, DateTimeOffset LoadedAt);
    private sealed record RecallItem(string Path, string Label);

    private readonly Dictionary<PeerInsertionTarget, PeerDraft> _peerDrafts = [];
    private readonly Dictionary<PeerInsertionTarget, string> _peerReceipts = [];
    private readonly Dictionary<PeerInsertionTarget, PeerDraft> _peerSubmissions = [];
    private readonly Dictionary<(string Device, string Task, string Conversation), PeerInsertionTarget> _lastPeerSubmission = [];
    private readonly HashSet<PeerInsertionTarget> _peerSending = [];
    private PeerInsertionTarget? _peerInsertionTarget;
    private bool _peerCanSend;
    private string _peerConversationPath = "";
    private ulong _peerCallsBefore;
    private CancellationTokenSource? _deviceRequest;
    private bool _updatingPeerList, _peerNetworkEnabled;
    private readonly Dictionary<string, System.Windows.Controls.Button> _peerGraphNodes = [];
    private readonly Dictionary<string, string> _peerGraphPlatforms = [];
    private readonly Dictionary<(string Device, bool Recall), PeerTaskPage> _peerTaskPages = [];
    private (string Device, bool Recall)? _loadingPeerScope;
    private (string Query, string Filter) _deviceFilter, _recallFilter;
    private static readonly TimeSpan PeerPageLifetime = TimeSpan.FromSeconds(25);
    private Point _peerPanStart;
    private Vector _peerPanOffset;
    private System.Windows.Input.MouseButton _peerPanButton;
    private (string Device, bool Recall)? _loadedPeerScope;

    private void LocalTasks_Click(object sender, RoutedEventArgs e)
    {
        if (PeerConversationView.Visibility == Visibility.Visible) ClosePeerConversation();
        DeviceArea.Visibility = Visibility.Collapsed;
        LocalTaskArea.Visibility = Visibility.Visible;
        _deviceRequest?.Cancel();
    }

    private async void Devices_Click(object sender, RoutedEventArgs e)
    {
        LocalTaskArea.Visibility = Visibility.Collapsed;
        DeviceArea.Visibility = Visibility.Visible;
        if (PeerDevicesList.Items.Count == 0) await LoadDevicesAsync();
        else if (PeerConversationView.Visibility != Visibility.Visible) await RefreshDeviceViewAsync();
    }

    private async void DevicesRefresh_Click(object sender, RoutedEventArgs e)
    {
        _peerTaskPages.Clear();
        await LoadDevicesAsync();
    }

    private async Task RunDeviceQueryAsync(Func<CancellationToken, Task> operation, Action? failed = null)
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
            {
                DeviceStatus.Text = error is OperationCanceledException ? "连接超时" : error.Message;
                failed?.Invoke();
            }
        }
        finally
        {
            if (ReferenceEquals(_deviceRequest, request)) _deviceRequest = null;
        }
    }

    private async Task LoadDevicesAsync()
    {
        if (PeerConversationView.Visibility == Visibility.Visible)
            ClosePeerConversation();
        var previous = (PeerDevicesList.SelectedItem as PeerDevice)?.Id ?? "";
        await RunDeviceQueryAsync(async token =>
        {
            var document = await _client.DeviceRequestAsync("/v1/peers", token);
            token.ThrowIfCancellationRequested();
            var rows = Rows(document, "peers").Select(row => new PeerDevice(Field(row, "id"),
                Field(row, "display_name", "远程设备"), "", IsTrue(row, "recall_host"))).ToArray();
            var local = document.TryGetProperty("local", out var self) ? self : default;
            PeerDevice[] choices = [new("", "所有设备"), new(LocalPeer, "本机", Field(local, "platform"), IsTrue(local, "recall_host")), .. rows];
            _updatingPeerList = true;
            PeerDevicesList.ItemsSource = choices;
            PeerDevicesList.SelectedItem = choices.FirstOrDefault(row => row.Id == previous) ?? choices[0];
            _updatingPeerList = false;
            _loadedPeerScope = null;
            _peerNetworkEnabled = IsTrue(document, "enabled");
            BuildPeerGraph(choices);
            DeviceDirectoryStatus.Text = _peerNetworkEnabled
                ? rows.Length == 0 ? "尚未配置远程设备" : ""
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
        if (_updatingPeerList || DeviceArea?.Visibility != Visibility.Visible || PeerDevicesList.SelectedItem is not PeerDevice) return;
        if (PeerConversationView.Visibility == Visibility.Visible) ClosePeerConversation();
        if (DeviceViews.SelectedIndex is 0 or 1) await RefreshDeviceViewAsync();
    }

    private Task RefreshDeviceViewAsync()
    {
        if (DeviceViews.SelectedIndex is 0 or 1 or 3)
        {
            var host = DeviceViews.SelectedIndex switch
            {
                1 => PeerGraphTaskHost,
                3 => RecallTaskHost,
                _ => PeerTaskModeHost,
            };
            MovePeerTasksInto(host);
            UpdatePeerGraphSelection();
            if (PeerDevicesList.SelectedItem is not PeerDevice device) return Task.CompletedTask;
            var scope = CurrentPeerScope(device);
            if ((_loadedPeerScope == scope && _peerTaskPages.TryGetValue(scope, out var page) && PeerPageIsFresh(page)) ||
                (_loadingPeerScope == scope && _deviceRequest is { IsCancellationRequested: false }))
                return Task.CompletedTask;
            return LoadPeerTasksAsync(false, useCache: true);
        }
        return DeviceViews.SelectedIndex == 4 ? ReloadRecallInboxAsync() : RunDeviceQueryAsync(async token =>
        {
            var view = await _client.DeviceRequestAsync("/v1/recall/authority", token);
            token.ThrowIfCancellationRequested();
            RecallAuthority.Text = Field(view, "connection") == "disabled" ? "Recall 已关闭"
                : $"{Field(view, "authority_device_name")}   ·   {Field(view, "connection")}   ·   版本 {Field(view, "store_revision")}";
            if (view.TryGetProperty("frozen", out var frozen) && frozen.ValueKind == JsonValueKind.True)
                RecallAuthority.Text += "   ·   只读归档";
            if (view.TryGetProperty("storage", out var storage) &&
                long.TryParse(Field(storage, "storage_bytes"), out var bytes))
            {
                const double mib = 1024 * 1024;
                RecallAuthority.Text += $"   ·   存储 {bytes / mib:0.0} MiB";
                if (long.TryParse(Field(storage, "max_storage_bytes"), out var limit))
                    RecallAuthority.Text += $" / {limit / mib:0.0} MiB";
                if (IsTrue(storage, "near_limit")) RecallAuthority.Text += "   ·   接近容量上限";
            }
        });
    }

    private void MovePeerTasksInto(ContentControl host)
    {
        if (ReferenceEquals(host.Content, PeerTasksPanel)) return;
        if (PeerTasksPanel.Parent is ContentControl previous) previous.Content = null;
        host.Content = PeerTasksPanel;
    }

    private void BuildPeerGraph(IReadOnlyList<PeerDevice> devices)
    {
        _peerGraphNodes.Clear();
        _peerGraphPlatforms.Clear();
        PeerGraphCanvas.Children.Clear();

        var local = devices[1];
        var remotes = devices.Skip(2).ToArray();
        var columns = Math.Clamp(remotes.Length, 1, PeerGraphColumns);
        var rows = (remotes.Length + columns - 1) / columns;
        PeerGraphCanvas.Width = columns * (PeerGraphNodeWidth + PeerGraphSpacing) + PeerGraphSpacing;
        PeerGraphCanvas.Height = (rows + 1) * (PeerGraphNodeHeight + PeerGraphSpacing) + PeerGraphSpacing;
        var center = new Point(PeerGraphCanvas.Width / 2, PeerGraphSpacing + PeerGraphNodeHeight / 2);
        for (var index = 0; index < remotes.Length; index++)
        {
            var column = index % columns;
            var row = index / columns;
            var point = new Point(PeerGraphSpacing + PeerGraphNodeWidth / 2 + column * (PeerGraphNodeWidth + PeerGraphSpacing),
                center.Y + (row + 1) * (PeerGraphNodeHeight + PeerGraphSpacing));
            if (_peerNetworkEnabled)
            {
                var line = new System.Windows.Shapes.Line
                {
                    X1 = center.X, Y1 = center.Y, X2 = point.X, Y2 = point.Y, StrokeThickness = 1,
                    IsHitTestVisible = false,
                };
                line.SetResourceReference(System.Windows.Shapes.Shape.StrokeProperty, "SeparatorBrush");
                Canvas.SetZIndex(line, -1);
                PeerGraphCanvas.Children.Add(line);
            }
            AddPeerGraphNode(remotes[index], point);
        }
        AddPeerGraphNode(local, center);
        UpdatePeerGraphSelection();
    }

    private void AddPeerGraphNode(PeerDevice device, Point position)
    {
        var button = new System.Windows.Controls.Button
        {
            Width = PeerGraphNodeWidth, Height = PeerGraphNodeHeight, Margin = new Thickness(0),
            HorizontalContentAlignment = System.Windows.HorizontalAlignment.Left,
            Content = GraphNodeLabel(device, device.Platform, ""),
            Tag = device,
        };
        System.Windows.Automation.AutomationProperties.SetName(button, device.Name);
        button.Click += (_, _) => PeerDevicesList.SelectedItem = device;
        button.KeyDown += (_, e) =>
        {
            if (e.Key != System.Windows.Input.Key.Enter) return;
            PeerDevicesList.SelectedItem = device;
            e.Handled = true;
        };
        Canvas.SetLeft(button, position.X - PeerGraphNodeWidth / 2);
        Canvas.SetTop(button, position.Y - PeerGraphNodeHeight / 2);
        _peerGraphNodes.Add(device.Id, button);
        PeerGraphCanvas.Children.Add(button);
    }

    private static string GraphNodeLabel(PeerDevice device, string platform, string state)
    {
        var system = platform switch
        {
            "windows" => "Windows", "darwin" => "macOS", "linux" => "Linux", "android" => "Android",
            _ => "",
        };
        var status = state switch
        {
            "completed" or "partial" => "可访问",
            "cached" => "离线缓存",
            "denied" => "无访问权限",
            "unavailable" => "暂不可达",
            _ => device.Id == LocalPeer ? "本机" : "未获取",
        };
        var role = device.RecallHost ? "   Recall 主机" : "";
        return device.Name + role + "\n" + (system.Length > 0 ? system + "   " : "") + status;
    }

    private void UpdatePeerGraphSelection()
    {
        var selected = (PeerDevicesList.SelectedItem as PeerDevice)?.Id;
        foreach (var (id, node) in _peerGraphNodes)
            node.SetResourceReference(System.Windows.Controls.Control.BorderBrushProperty, id == selected ? "AccentBrush" : "ActionBorderBrush");
    }

    private void UpdatePeerGraphDevice(string id, string platform, string state)
    {
        if (!_peerGraphNodes.TryGetValue(id, out var node) || node.Tag is not PeerDevice device) return;
        if (platform.Length == 0 && _peerGraphPlatforms.TryGetValue(id, out var saved)) platform = saved;
        if (platform.Length == 0) platform = device.Platform;
        _peerGraphPlatforms[id] = platform;
        node.Content = GraphNodeLabel(device, platform, state);
    }

    private void FitPeerGraph_Click(object sender, RoutedEventArgs e)
    {
        var scale = Math.Min(PeerGraphViewport.ViewportWidth / PeerGraphCanvas.Width,
            PeerGraphViewport.ViewportHeight / PeerGraphCanvas.Height);
        if (!double.IsFinite(scale) || scale <= 0) return;
        PeerGraphZoom.Value = Math.Min(1, scale);
        PeerGraphViewport.ScrollToHorizontalOffset(0);
        PeerGraphViewport.ScrollToVerticalOffset(0);
    }

    private void PeerGraphZoom_Changed(object sender, RoutedPropertyChangedEventArgs<double> e)
    {
        if (PeerGraphScale is null) return;
        PeerGraphScale.ScaleX = PeerGraphScale.ScaleY = e.NewValue;
    }

    private void PeerGraphMouseDown(object sender, System.Windows.Input.MouseButtonEventArgs e)
    {
        if (e.ChangedButton != System.Windows.Input.MouseButton.Middle &&
            (e.ChangedButton != System.Windows.Input.MouseButton.Left || !ReferenceEquals(e.OriginalSource, PeerGraphCanvas)))
            return;
        _peerPanStart = e.GetPosition(PeerGraphViewport);
        _peerPanOffset = new Vector(PeerGraphViewport.HorizontalOffset, PeerGraphViewport.VerticalOffset);
        _peerPanButton = e.ChangedButton;
        PeerGraphViewport.CaptureMouse();
        e.Handled = true;
    }

    private void PeerGraphMouseMove(object sender, System.Windows.Input.MouseEventArgs e)
    {
        if (!PeerGraphViewport.IsMouseCaptured) return;
        var offset = _peerPanOffset + (_peerPanStart - e.GetPosition(PeerGraphViewport));
        PeerGraphViewport.ScrollToHorizontalOffset(offset.X);
        PeerGraphViewport.ScrollToVerticalOffset(offset.Y);
        e.Handled = true;
    }

    private void PeerGraphMouseUp(object sender, System.Windows.Input.MouseButtonEventArgs e)
    {
        if (!PeerGraphViewport.IsMouseCaptured || e.ChangedButton != _peerPanButton) return;
        PeerGraphViewport.ReleaseMouseCapture();
        e.Handled = true;
    }

    private (string Device, bool Recall) CurrentPeerScope(PeerDevice device) =>
        DeviceViews.SelectedIndex == 3 ? ("", true) : (device.Id, false);

    private async void PeerTasksSearch_Click(object sender, RoutedEventArgs e) => await LoadPeerTasksAsync(false);
    private async void PeerTasksMore_Click(object sender, RoutedEventArgs e) => await LoadPeerTasksAsync(true);

    private static bool PeerPageIsFresh(PeerTaskPage page) => DateTimeOffset.UtcNow - page.LoadedAt < PeerPageLifetime;

    private void ShowPeerTaskPage(PeerTaskPage page)
    {
        if (!ReferenceEquals(PeerTasksList.ItemsSource, page.Tasks)) PeerTasksList.ItemsSource = page.Tasks;
        PeerTasksEmpty.Visibility = page.Tasks.Length == 0 ? Visibility.Visible : Visibility.Collapsed;
        PeerTasksMore.Visibility = page.Cursor.Length == 0 ? Visibility.Collapsed : Visibility.Visible;
        PeerCoverage.Text = page.Coverage;
        PeerCoverage.ToolTip = page.CoverageDetails;
    }

    private async Task LoadPeerTasksAsync(bool more, bool useCache = false)
    {
        if (PeerDevicesList.SelectedItem is not PeerDevice device) return;
        var scope = CurrentPeerScope(device);
        var filter = scope.Recall ? _recallFilter : _deviceFilter;
        if (!more && !useCache)
        {
            filter = (PeerTaskQuery.Text.Trim(), (PeerTaskStatus.SelectedItem as ComboBoxItem)?.Tag as string ?? "");
            if (scope.Recall) _recallFilter = filter;
            else _deviceFilter = filter;
        }
        var (queryText, status) = (filter.Query ?? "", filter.Filter ?? "");
        if (useCache)
        {
            PeerTaskQuery.Text = queryText;
            PeerTaskStatus.SelectedValue = status;
        }
        if (_loadedPeerScope != scope)
        {
            _deviceRequest?.Cancel();
            DeviceStatus.Text = "";
        }
        _peerTaskPages.TryGetValue(scope, out var cached);
        if (more && (cached is null || cached.Cursor.Length == 0)) return;
        if (useCache && cached is not null && cached.Query == queryText && cached.Filter == status && PeerPageIsFresh(cached))
        {
            _loadedPeerScope = scope;
            ShowPeerTaskPage(cached);
            return;
        }
        if (!more)
        {
            _loadedPeerScope = null;
            PeerTasksMore.Visibility = Visibility.Collapsed;
            PeerTasksEmpty.Visibility = Visibility.Collapsed;
            PeerTasksList.ItemsSource = null;
            SetPeerComposer(null);
            PeerCoverage.Text = "";
        }
        var filters = $"&query={Escape(queryText)}&status={Escape(status)}";
        var recall = scope.Recall;
        var local = scope.Device == LocalPeer;
        var all = scope.Device.Length == 0;
        var directory = all || local;
        var route = directory
            ? (recall ? "/v1/recall/tasks?limit=50" : "/v1/peer-tasks?limit=50") + (more ? $"&cursor={Escape(cached!.Cursor)}" : filters + (local ? "&source=self" : ""))
            : $"/v1/peers/{Escape(device.Id)}/tasks?limit=50" + filters +
              (more ? $"&snapshot={Escape(cached!.Snapshot)}&cursor={Escape(cached.Cursor)}" : "");
        _loadingPeerScope = scope;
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
                var source = Field(row, "source_id", scope.Device);
                if (localRecall && source == "self") source = "";
                var name = source.Length == 0 ? "本机" : Field(row, "source_name");
                var state = Field(row, "status") switch
                {
                    "active" => "运行中", "blocked" => "已暂停", "completed" => "已完成", _ => "",
                };
                var project = Field(row, "project");
                var total = Field(row, "plan_total");
                var progress = total.Length == 0 ? "" : Field(row, "plan_completed", "0") + "/" + total;
                var updated = DateTimeOffset.TryParse(Field(row, "updated_at"), out var time) ? time.ToLocalTime().ToString("g") : "";
                var freshness = Field(row, "freshness") == "cached" ? "离线缓存" : "";
                var label = string.Join("   ·   ", new[] { title, project, all ? name : device.Name, state, progress, updated, freshness }
                    .Where(part => part.Length > 0));
                return new PeerTask(source, Field(row, "conversation_id"), Field(row, "task_id"), title, label, Field(row, "device_id"), recall);
            });
            var coverageText = "";
            var coverageDetails = "";
            if (directory)
            {
                var coverage = Rows(view, "coverage").ToArray();
                if (!recall)
                    foreach (var source in coverage)
                    {
                        var sourceId = Field(source, "source_id");
                        UpdatePeerGraphDevice(sourceId.Length == 0 ? LocalPeer : sourceId, Field(source, "platform"), Field(source, "state"));
                    }
                var count = coverage.Count(row => Field(row, "state") == "completed");
                coverageText = $"{count}/{coverage.Length} 台设备已读完";
                coverageDetails = string.Join("\n", coverage.Where(row => Field(row, "state") != "completed")
                    .Select(row => Field(row, "source_name") + "  ·  " + (Field(row, "state") switch
                    {
                        "denied" => "无访问权限",
                        "partial" => "部分任务",
                        "cached" => "离线缓存",
                        _ => "暂不可达"
                    })));
            }
            else UpdatePeerGraphDevice(device.Id, Field(view, "platform"), "completed");
            var current = more ? cached!.Tasks : [];
            var page = new PeerTaskPage(current.Concat(rows).ToArray(), queryText, status,
                Field(view, "snapshot"), Field(view, "next_cursor"), coverageText, coverageDetails,
                more ? cached!.LoadedAt : DateTimeOffset.UtcNow);
            _peerTaskPages[scope] = page;
            _loadedPeerScope = scope;
            ShowPeerTaskPage(page);
        }, !directory ? () => UpdatePeerGraphDevice(device.Id, "", "unavailable") : null);
        if (_deviceRequest is null) _loadingPeerScope = null;
    }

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
            var calls = await _client.DeviceRequestAsync(path + "/calls", token);
            token.ThrowIfCancellationRequested();
            var thread = Field(detail, "thread_id");
            var canSend = thread.Length != 0 && Field(detail, "task_id") == task.TaskId && IsTrue(detail, "can_insert");
            var target = canSend
                ? new PeerInsertionTarget(task.DeviceId, task.TaskId, task.ConversationId, thread)
                : IsTrue(detail, "can_check_insertion")
                    ? _lastPeerSubmission.GetValueOrDefault((task.DeviceId, task.TaskId, task.ConversationId))
                    : null;
            SetPeerComposer(target, canSend);
            _peerConversationPath = path;
            ShowPeerCalls(calls, append: false);
            PeerConversationTitle.Text = Field(detail, "title", task.Title);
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
        })));
        var current = append && PeerCallTimeline.ItemsSource is IEnumerable<ExecutionCallRow> existing ? existing : [];
        var byId = current.Concat(rows).DistinctBy(row => row.Id).OrderByDescending(row => row.LastActivityAt).ToArray();
        PeerCallTimeline.ItemsSource = byId;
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

    private static bool IsTrue(JsonElement value, string key) => value.ValueKind == JsonValueKind.Object &&
        value.TryGetProperty(key, out var field) && field.ValueKind == JsonValueKind.True;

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
        _lastPeerSubmission[(target.Device, target.Task, target.Conversation)] = target;
        _peerReceipts[target] = "正在发送";
        UpdatePeerComposer(target);
        try
        {
            var reply = await _client.SubmitPeerInsertionAsync(target.Device, target.Task, target.Conversation, target.Thread,
                draft.Submission, draft.Text, _lifetime.Token);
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
                $"?conversation_id={Escape(target.Conversation)}&submission_id={Escape(draft.Submission)}";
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
