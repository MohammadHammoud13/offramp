package main

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

const startupTask = "Offramp"

var (
	errNotHome = errors.New("Offramp is not in the right folder")
	errLock    = errors.New("Windows would not lock the Offramp folder")
	errFile    = errors.New("The task file could not be written")
	errCreate  = errors.New("Windows would not create the task")
	errRemove  = errors.New("Windows would not remove the task")
)

func startupHome(exe string) (string, bool) {
	files, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", false
	}
	home := filepath.Join(files, "Offramp")
	return home, strings.EqualFold(filepath.Dir(exe), home)
}

func startupXML(exe, sid string) string {
	escape := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%[1]s</UserId><Delay>PT5S</Delay></LogonTrigger></Triggers>
<Principals><Principal id="Author"><UserId>%[1]s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
<Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><AllowHardTerminate>true</AllowHardTerminate><StartWhenAvailable>false</StartWhenAvailable><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><Priority>5</Priority><Enabled>true</Enabled></Settings>
<Actions Context="Author"><Exec><Command>%[2]s</Command><Arguments>--tray</Arguments><WorkingDirectory>%[3]s</WorkingDirectory></Exec></Actions>
</Task>
`, escape(sid), escape(exe), escape(filepath.Dir(exe)))
}

func runHidden(path string, args ...string) ([]byte, error) {
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd.Output()
}

func (s *Service) system(name string, args ...string) ([]byte, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	return s.command(filepath.Join(dir, name), args...)
}

func fromOEM(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	wide := make([]uint16, len(b))
	n, err := windows.MultiByteToWideChar(1, 0, &b[0], int32(len(b)), &wide[0], int32(len(wide)))
	if err != nil {
		return ""
	}
	return windows.UTF16ToString(wide[:n])
}

func (s *Service) startupState() bool {
	out, err := s.system("schtasks.exe", "/Query", "/TN", startupTask, "/XML")
	if err != nil {
		return false
	}
	var task struct {
		Enabled string `xml:"Settings>Enabled"`
		Command string `xml:"Actions>Exec>Command"`
	}
	decoder := xml.NewDecoder(strings.NewReader(fromOEM(out)))
	decoder.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	return decoder.Decode(&task) == nil && task.Enabled != "false" && strings.EqualFold(task.Command, s.exe)
}

func (s *Service) lockHome() error {
	for _, target := range []string{s.home, filepath.Join(s.home, "*")} {
		for _, change := range [][]string{{"/setowner", "*S-1-5-32-544"}, {"/reset"}} {
			args := append(append([]string{target}, change...), "/L")
			if _, err := s.system("icacls.exe", args...); err != nil {
				return errLock
			}
		}
	}
	return nil
}

func (s *Service) createTask() error {
	if !s.allowed {
		return errNotHome
	}
	if err := s.lockHome(); err != nil {
		return err
	}
	var data bytes.Buffer
	_ = binary.Write(&data, binary.LittleEndian, utf16.Encode([]rune("\ufeff"+startupXML(s.exe, s.sid))))
	file, err := os.CreateTemp(s.home, "startup-*.xml")
	if err != nil {
		return errFile
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data.Bytes())
	if err = errors.Join(err, file.Close()); err != nil {
		return errFile
	}
	if _, err := s.system("schtasks.exe", "/Create", "/TN", startupTask, "/XML", file.Name(), "/F"); err != nil {
		return errCreate
	}
	return nil
}

func (s *Service) removeTask() error {
	if _, err := s.system("schtasks.exe", "/Delete", "/TN", startupTask, "/F"); err != nil {
		return errRemove
	}
	return nil
}

func (s *Service) setupStartup(exe string) {
	s.exe = exe
	s.home, s.allowed = startupHome(exe)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		s.log.Print("start with Windows: the user cannot be read")
		s.allowed = false
		return
	}
	s.sid = user.User.Sid.String()
}

func (s *Service) readStartup() {
	s.startupMu.Lock()
	defer s.startupMu.Unlock()
	on := s.startupState()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startupOn = on
}

func (s *Service) SetStartup(on bool) View {
	s.startupMu.Lock()
	defer s.startupMu.Unlock()
	change := s.removeTask
	if on {
		change = s.createTask
	}
	err := change()
	now := s.startupState()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startupOn, s.notice = now, ""
	if err != nil {
		s.notice = "Start with Windows was not changed. " + err.Error() + "."
		s.log.Printf("start with Windows not changed: %v", err)
	}
	return s.build()
}
