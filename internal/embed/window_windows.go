package embed

import (
	"os/exec"
	"syscall"
)

// createNoWindow is CREATE_NO_WINDOW. Claude Desktop runs `ucr mcp` without a console, and Windows
// would open a new console window for each question's helper.
const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}
