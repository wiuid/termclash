package cli

import (
	"fmt"
	"strings"

	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/rpc"
)

func (a *cliApp) cmdStatus(args []string) error {
	if len(args) != 0 {
		return apperr.New(apperr.CodeInvalidArgument, "status takes no arguments")
	}
	var st model.Status
	if err := a.client.CallTimeout(a.context(), rpc.MethodStatusGet, nil, &st); err != nil {
		return err
	}
	if a.opts.json {
		return a.emitJSON(st)
	}
	fmt.Fprintf(a.out, "TermClash %s  ·  daemon started %s\n", st.Version, formatTime(st.StartedAt))
	if st.Active != nil {
		if st.Active.Pending {
			fmt.Fprintln(a.out, "Pending   run termclash core reload to apply saved changes")
		}
		name := st.Active.ProfileName
		if name == "" {
			name = st.Active.ProfileID
		}
		fmt.Fprintf(a.out, "Core      ● running %s %s\n", st.Active.Core, st.Active.Version)
		fmt.Fprintf(a.out, "Profile   %s (%s)\n", name, st.Active.ProfileID)
		fmt.Fprintf(a.out, "Process   pid %d  ·  API %s (loopback only)\n", st.Active.PID, st.Active.APIAddr)
	} else {
		fmt.Fprintln(a.out, "Core      ○ stopped")
	}
	fmt.Fprintf(a.out, "Profiles  %d\n", st.ProfileCount)
	parts := make([]string, 0, len(st.Cores))
	for _, c := range st.Cores {
		if !c.Installed || len(c.Versions) == 0 {
			parts = append(parts, fmt.Sprintf("%s not installed", c.Core))
			continue
		}
		text := fmt.Sprintf("%s %s", c.Core, strings.Join(c.Versions, ", "))
		if c.ActiveVersion != "" {
			text += " (active " + c.ActiveVersion + ")"
		}
		parts = append(parts, text)
	}
	fmt.Fprintf(a.out, "Cores     %s\n", strings.Join(parts, "  ·  "))
	if st.LastExit != nil {
		state := "normal"
		if st.LastExit.Abnormal {
			state = "abnormal"
		}
		reason := st.LastExit.Reason
		if reason == "" {
			reason = "-"
		}
		fmt.Fprintf(a.out, "LastExit  %s (%s)  %s  %s  %s\n", st.LastExit.Core, st.LastExit.ProfileID, formatTime(st.LastExit.At), state, truncateCell(reason, 100))
	}
	return nil
}
