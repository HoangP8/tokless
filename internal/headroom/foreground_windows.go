//go:build windows

package headroom

func runHeadroomForeground(bin string, args []string) error {
	_, err := runHeadroomSupervised(bin, args)
	return err
}
