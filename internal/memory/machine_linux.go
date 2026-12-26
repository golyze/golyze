package memory

import "os"

func machine() (total, cgroup int64, known bool) { return linuxMemory(os.DirFS("/")) }
