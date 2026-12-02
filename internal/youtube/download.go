package youtube

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Download is a video saved to disk for playing without streaming it.
// Video and audio are kept as the separate files YouTube serves, so no
// merging tool such as ffmpeg is needed; players that take a separate audio
// track play them together. A format that has both is saved as Combined.
type Download struct {
	Info     Info
	Video    string
	Audio    string
	Combined string
}

// Files lists the download's files.
func (d Download) Files() []string {
	var files []string
	for _, path := range []string{d.Video, d.Audio, d.Combined} {
		if path != "" {
			files = append(files, path)
		}
	}
	return files
}

// downloadFormat is one file of a download.
type downloadFormat struct {
	id, ext string
	size    int64
	video   bool
	audio   bool
}

// Download saves source in the quality Resolve would play it at, as files
// named base.* in dir. progress, if set, is told how many of about how many
// bytes are saved. A live broadcast cannot be saved.
func (r *Resolver) Download(ctx context.Context, source string, height int, dir, base string, progress func(done, total int64)) (Download, error) {
	metadata, _, err := r.extractAttempts(ctx, source, height, true, true, defaultAttempts)
	if err != nil {
		return Download{}, err
	}
	stream := streamFrom(metadata, height)
	stream.Info = infoFrom(metadata, r.ytDlpPath())
	stream = stream.withSelected()
	if stream.Info.Live {
		return Download{}, errors.New("a live broadcast cannot be precached")
	}
	formats := downloadFormats(metadata)
	if len(formats) == 0 {
		return Download{}, errors.New("yt-dlp returned no video to download")
	}
	executable, _, err := r.tools(ctx)
	if err != nil {
		return Download{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Download{}, err
	}
	infoPath := filepath.Join(dir, base+".info.json")
	if err := os.WriteFile(infoPath, metadata.raw, 0o600); err != nil {
		return Download{}, err
	}
	defer os.Remove(infoPath)
	ids := make([]string, len(formats))
	var total int64
	for index, format := range formats {
		ids[index] = format.id
		total += format.size
	}
	r.mu.Lock()
	account := r.account
	r.mu.Unlock()
	// The formats were chosen and checked by the extraction above; yt-dlp
	// downloads them from its saved answer instead of asking YouTube again.
	args := []string{
		"--ignore-config", "--load-info-json", infoPath, "--no-playlist",
		"--format", strings.Join(ids, ","), "--output", filepath.Join(dir, base+".%(format_id)s.%(ext)s"),
		"--no-warnings", "--no-colors", "--newline", "--no-mtime", "--no-overwrites", "--continue",
		"--retries", "10", "--fragment-retries", "10",
		"--progress-template", "download:faro-progress %(info.format_id)s %(progress.downloaded_bytes)s %(progress.total_bytes)s %(progress.total_bytes_estimate)s",
	}
	args = append(args, account.args()...)
	done := make(map[string]int64)
	report := func(line string) {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[0] != "faro-progress" || progress == nil {
			return
		}
		downloaded, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			return
		}
		done[fields[1]] = downloaded
		var sum int64
		for _, value := range done {
			sum += value
		}
		progress(sum, max(total, sum))
	}
	if err := runLines(ctx, executable, args, report); err != nil {
		return Download{}, fmt.Errorf("yt-dlp could not download the video: %s", conciseError(err))
	}
	result := Download{Info: stream.Info}
	for _, format := range formats {
		path := filepath.Join(dir, base+"."+format.id+"."+format.ext)
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return Download{}, fmt.Errorf("yt-dlp did not save %s", filepath.Base(path))
		}
		switch {
		case format.video && format.audio:
			result.Combined = path
		case format.video:
			result.Video = path
		default:
			result.Audio = path
		}
	}
	if result.Video != "" && result.Audio == "" {
		// A video without its audio would play silently.
		return Download{}, errors.New("yt-dlp saved the video without its audio")
	}
	return result, nil
}

// downloadFormats lists the formats yt-dlp chose to play.
func downloadFormats(metadata extractOutput) []downloadFormat {
	var formats []downloadFormat
	add := func(id, ext, vcodec, acodec string, size, approx float64) {
		if id == "" || ext == "" || strings.ContainsAny(id, `/\`) || strings.ContainsAny(ext, `/\`) {
			return
		}
		formats = append(formats, downloadFormat{
			id: id, ext: ext, size: int64(max(size, approx)),
			video: vcodec != "" && vcodec != "none", audio: acodec != "" && acodec != "none",
		})
	}
	for _, format := range metadata.RequestedFormats {
		if format.HasDRM {
			continue
		}
		add(format.FormatID, format.Ext, format.VCodec, format.ACodec, format.Filesize, format.FilesizeApprox)
	}
	if len(formats) == 0 {
		add(metadata.FormatID, metadata.Ext, metadata.VCodec, metadata.ACodec, metadata.Filesize, metadata.FilesizeApprox)
	}
	return formats
}

// runLines runs a command and hands each line it prints to line. Stderr
// becomes the error message when the command fails.
func runLines(ctx context.Context, executable string, args []string, line func(string)) error {
	command := newCommandContext(ctx, executable, args...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line(scanner.Text())
	}
	if err := command.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		message := strings.TrimSpace(stderr.String())
		if len(message) > 1200 {
			message = message[len(message)-1200:]
		}
		if message != "" {
			return errors.New(message)
		}
		return err
	}
	return nil
}
