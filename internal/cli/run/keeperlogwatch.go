package run

// keeperLogWatch is the EVENT a printing wait sleeps on beside the exit event (CBT-D14): the kernel's
// word that the keeper's log file was written to. It carries no data and is a hint only: the wait
// reads the log to its end each time it wakes, so several writes may arrive as one event. The
// returned channel holds at most one pending event and is never closed; cancel releases the watch
// and is safe to call more than once. A nil channel means the watch cannot be armed (no log file yet,
// a kernel limit, another platform), and the wait polls. A var so a test stands in for the kernel.
var keeperLogWatch = watchLogWrites
