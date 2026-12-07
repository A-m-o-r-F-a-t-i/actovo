using System.ComponentModel;

namespace Actovo.Workbench;

public sealed partial class ExecutionCallRow
{
    public ExecutionGroup? ExecutionGroup { get; internal set; }
    public bool IsFileMutation => _value.Flag("file_mutation");
    internal string ExecutionGroupId => _value.Text("execution_group_id");
    internal string GroupThreadId => _value.Text("thread_id", _value.Text("task_thread_id"));
    internal string ContinuationChain => _value.Field("continuation_page").Text("chain_id");
    internal string ContinuationTool => _value.Field("continuation_page").Text("source_tool");
    internal DateTimeOffset? GroupStart => RequestReceivedAt ?? _value.Date("created_at") ?? _value.Date("started_at") ?? LastActivityAt;
}

public sealed class ExecutionGroup : INotifyPropertyChanged
{
    private string _heading = "";
    private string _summary = "";
    private bool _isExpanded;
    public event PropertyChangedEventHandler? PropertyChanged;
    public bool IsStandalone { get; init; }
    internal bool IsContinuation { get; init; }
    public bool IsExpanded
    {
        get => _isExpanded;
        set
        {
            if (_isExpanded == value) return;
            _isExpanded = value;
            PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(IsExpanded)));
        }
    }
    public string Heading => _heading;
    public string Summary => _summary;

    internal void Update(IReadOnlyList<ExecutionCallRow> calls)
    {
        if (IsStandalone) return;
        var first = calls[0].GroupStart?.ToLocalTime().ToString("t") ?? "";
        var last = calls[^1].GroupStart?.ToLocalTime().ToString("t") ?? "";
        var times = first == last || last.Length == 0 ? first : first + "–" + last;
        var important = calls.LastOrDefault(row => row.NeedsApproval || row.Status == "failed") ?? calls[^1];
        var heading = string.Join(" · ", new[] { "ACTOVO", times, important.State }.Where(value => value.Length > 0));
        var summary = IsContinuation ? $"{important.ContinuationTool}  ·  {calls.Count} 次读取 · {important.State}"
            : $"{important.Title}  ·  {calls.Count} 次调用";
        if (_heading == heading && _summary == summary) return;
        _heading = heading;
        _summary = summary;
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(null));
    }
}

internal static class ExecutionGroups
{
    private const double HeaderHeight = 68;

    internal static (string Id, double Within) Anchor(IReadOnlyList<ExecutionCallRow> rows, double offset, double callHeight)
    {
        var position = 0.0;
        var anchor = (Id: "", Within: 0.0);
        foreach (var item in VisibleRows(rows, callHeight))
        {
            anchor = (item.Id, Math.Clamp(offset - position, 0, item.Height));
            if (offset < position + item.Height) break;
            position += item.Height;
        }
        return anchor;
    }

    internal static double? OffsetOf(IReadOnlyList<ExecutionCallRow> rows, string id, double callHeight)
    {
        var position = 0.0;
        var groupHeader = id.StartsWith("group:", StringComparison.Ordinal);
        var group = groupHeader ? rows.FirstOrDefault(row => row.Id == id[6..])?.ExecutionGroup : null;
        foreach (var item in VisibleRows(rows, callHeight))
        {
            if (item.Id == id || group is not null && item.Id.StartsWith("group:", StringComparison.Ordinal) && item.Group == group)
                return position;
            position += item.Height;
        }
        return null;
    }

    private static IEnumerable<(string Id, ExecutionGroup? Group, double Height)> VisibleRows(IEnumerable<ExecutionCallRow> rows, double callHeight)
    {
        foreach (var partition in rows.GroupBy(row => (object?)row.ExecutionGroup ?? row))
        {
            var head = partition.First();
            var group = head.ExecutionGroup;
            if (group is { IsStandalone: false }) yield return ("group:" + head.Id, group, HeaderHeight);
            if (group is not { IsStandalone: false, IsExpanded: false })
                foreach (var row in partition)
                    yield return (row.Id, group, row.IsInsertion ? InsertionTimeline.MessageRowHeight : callHeight);
        }
    }

    internal static bool Assign(IReadOnlyList<ExecutionCallRow> rows)
    {
        var changed = false;
        var current = new List<ExecutionCallRow>();
        var used = new HashSet<ExecutionGroup>();
        var continuationChains = rows.Where(row => row.ContinuationChain.Length > 0)
            .ToLookup(row => row.ContinuationChain);
        var addedChains = new HashSet<string>(StringComparer.Ordinal);

        void Finish()
        {
            if (current.Count == 0) return;
            var standalone = current[0].IsInsertion;
            var continuation = current[0].ContinuationChain.Length > 0;
            var previous = current.Select(row => row.ExecutionGroup).OfType<ExecutionGroup>().Distinct().ToArray();
            var expanded = previous.Any(item => item.IsContinuation == continuation && item.IsExpanded);
            var group = previous.FirstOrDefault(item => !used.Contains(item) && item.IsStandalone == standalone && item.IsContinuation == continuation)
                ?? new ExecutionGroup { IsStandalone = standalone, IsContinuation = continuation, IsExpanded = expanded };
            used.Add(group);
            if (expanded) group.IsExpanded = true;
            group.Update(current);
            foreach (var row in current)
            {
                if (row.ExecutionGroup == group) continue;
                row.ExecutionGroup = group;
                changed = true;
            }
            current.Clear();
        }

        foreach (var row in rows)
        {
            if (row.ContinuationChain.Length > 0)
            {
                Finish();
                if (addedChains.Add(row.ContinuationChain))
                {
                    current.AddRange(continuationChains[row.ContinuationChain]);
                    Finish();
                }
                continue;
            }
            if (current.Count > 0 && !CanGroup(current[^1], row)) Finish();
            current.Add(row);
        }
        Finish();
        return changed;
    }

    private static bool CanGroup(ExecutionCallRow previous, ExecutionCallRow next)
    {
        if (previous.IsInsertion || next.IsInsertion || previous.NeedsApproval || next.NeedsApproval ||
            previous.ConversationId != next.ConversationId || previous.TaskId != next.TaskId || previous.GroupThreadId != next.GroupThreadId)
            return false;
        if (previous.ExecutionGroupId.Length > 0 || next.ExecutionGroupId.Length > 0)
            return previous.ExecutionGroupId == next.ExecutionGroupId;
        return previous.GroupStart is { } start && next.GroupStart is { } end && (end - start).Duration() <= TimeSpan.FromMinutes(5);
    }
}
