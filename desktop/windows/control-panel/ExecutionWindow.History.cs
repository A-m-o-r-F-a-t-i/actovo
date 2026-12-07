using System.IO;
using System.Net.Http;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Threading;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private bool _hasOlderCalls, _loadingOlderCalls, _restoringCallScroll, _historyReadFailed;
    private bool _fileEditsOnly;
    private CallScrollAnchor? _beforeFileFilter;
    private sealed record CallScrollAnchor(int Generation, string Id, double WithinRow, double AbsoluteOffset);

    private CallScrollAnchor CaptureCallAnchor()
    {
        var offset = FindVisualChild<ScrollViewer>(CallsList)?.VerticalOffset ?? 0;
        var height = (double)FindResource("ExecutionRowHeight");
        var anchor = ExecutionGroups.Anchor(VisibleCallRows(), offset, height);
        return new(_generation, anchor.Id, anchor.Within, offset);
    }
    private async Task RestoreCallAnchorAsync(CallScrollAnchor anchor)
    {
        if (_closed || anchor.Generation != _generation) return;
        _restoringCallScroll = true;
        try
        {
            await Dispatcher.InvokeAsync(() =>
            {
                if (_closed || anchor.Generation != _generation) return;
                var position = anchor.Id.Length > 0 ? ExecutionGroups.OffsetOf(VisibleCallRows(), anchor.Id, (double)FindResource("ExecutionRowHeight")) : null;
                var offset = position.HasValue ? position.Value + anchor.WithinRow : anchor.AbsoluteOffset;
                CallsList.UpdateLayout();
                FindVisualChild<ScrollViewer>(CallsList)?.ScrollToVerticalOffset(Math.Max(0, offset));
            }, DispatcherPriority.Loaded);
        }
        finally { _restoringCallScroll = false; }
    }
    private async Task TryLoadOlderCallsAsync(bool retry = false)
    {
        if (_closed || _selected is null || !_hasOlderCalls || _before == 0 || _loadingOlderCalls || _following || _historyReadFailed && !retry) return;
        var scroll = FindVisualChild<ScrollViewer>(CallsList);
        if (scroll is null || !retry && scroll.VerticalOffset > Math.Max(72, scroll.ViewportHeight * 0.1)) return;
        var anchor = CaptureCallAnchor();
        var epoch = _streamEpoch;
        _loadingOlderCalls = true;
        HistoryRetryButton.Visibility = Visibility.Collapsed;
        try
        {
            await LoadCallsAsync(true);
            if (_closed || epoch != _streamEpoch || anchor.Generation != _generation) return;
            _historyReadFailed = false;
            await RestoreCallAnchorAsync(anchor);
        }
        catch (OperationCanceledException) { }
        catch (Exception ex) when (ex is HttpRequestException or IOException or JsonException or InvalidOperationException)
        {
            if (_closed || epoch != _streamEpoch || anchor.Generation != _generation) return;
            _historyReadFailed = true;
            HistoryRetryButton.ToolTip = ex.Message;
            HistoryRetryButton.Visibility = Visibility.Visible;
        }
        finally { _loadingOlderCalls = false; }
    }
    private async void RetryHistory_Click(object sender, RoutedEventArgs e) => await TryLoadOlderCallsAsync(true);

    private void ScrollToLatestCall() => FindVisualChild<ScrollViewer>(CallsList)?.ScrollToEnd();

    private IReadOnlyList<ExecutionCallRow> VisibleCallRows() => _fileEditsOnly ? Calls.Where(row => row.IsFileMutation).ToArray() : Calls;

    private bool MatchesFileEditFilter(object row) => !_fileEditsOnly || row is ExecutionCallRow { IsFileMutation: true };

    private async void FileEditsOnly_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not System.Windows.Controls.CheckBox checkbox) return;
        var enabled = checkbox.IsChecked == true;
        if (enabled == _fileEditsOnly) return;
        var anchor = !_following ? CaptureCallAnchor() : null;
        _fileEditsOnly = enabled;
        LocalFileEditsOnly.IsChecked = PeerFileEditsOnly.IsChecked = enabled;
        var updating = _updating;
        _updating = true;
        try
        {
            System.Windows.Data.CollectionViewSource.GetDefaultView(Calls).Refresh();
            if (PeerCallTimeline.ItemsSource is System.ComponentModel.ICollectionView peerView) peerView.Refresh();
        }
        finally { _updating = updating; }
        UpdateEmpty();
        if (enabled) _beforeFileFilter = anchor;
        if (!enabled && _beforeFileFilter?.Generation == _generation) anchor = _beforeFileFilter;
        if (!enabled) _beforeFileFilter = null;
        if (anchor is not null) await RestoreCallAnchorAsync(anchor);
        else if (_following) ScrollToLatestCall();
    }
}
