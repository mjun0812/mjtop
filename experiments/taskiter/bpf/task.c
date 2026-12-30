// CO-RE resolves the fields against the running kernel's BTF.
struct seq_file;
struct bpf_iter_meta { struct seq_file *seq; } __attribute__((preserve_access_index));
struct task_struct { int pid, tgid; } __attribute__((preserve_access_index));
struct bpf_iter__task {
    struct bpf_iter_meta *meta;
    struct task_struct *task;
} __attribute__((preserve_access_index));

static long (*bpf_seq_write)(struct seq_file *, const void *, unsigned int) = (void *)127;

__attribute__((section("iter/task"), used))
int list_pids(struct bpf_iter__task *ctx)
{
    struct task_struct *task = ctx->task;
    if (!task)
        return 0;
    // /proc lists thread group leaders. PID zero is the idle task.
    int pid = task->pid;
    if (pid > 0 && pid == task->tgid)
        bpf_seq_write(ctx->meta->seq, &pid, sizeof(pid));
    return 0;
}

char _license[] __attribute__((section("license"), used)) = "GPL";
