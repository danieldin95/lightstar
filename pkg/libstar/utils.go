package libstar

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"github.com/satori/go.uuid"
	"io"
	"io/ioutil"
	"math/rand"
	"net"
	"os"
	"os/signal"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

func GenToken(n int) string {
	letters := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	buffer := make([]byte, n)

	size := len(letters)
	rand.Seed(time.Now().UnixNano())
	for i := range buffer {
		buffer[i] = letters[rand.Int63()%int64(size)]
	}
	return string(buffer)
}

func GenEthAddr(n int) []byte {
	if n == 0 {
		n = 6
	}
	data := make([]byte, n)
	rand.Seed(time.Now().UnixNano())
	for i := range data {
		data[i] = byte(rand.Uint32() & 0xFF)
	}
	data[0] &= 0xfe
	return data
}

func FunName(i interface{}) string {
	return runtime.FuncForPC(reflect.ValueOf(i).Pointer()).Name()
}

func Netmask2Len(s string) int {
	mask := net.IPMask(net.ParseIP(s).To4())
	prefixSize, _ := mask.Size()

	return prefixSize
}

func PrettySecs(t uint64) string {
	min := t / 60
	if min < 60 {
		return fmt.Sprintf("%dm%ds", min, t%60)
	}
	hours := min / 60
	if hours < 24 {
		return fmt.Sprintf("%dh%dm", hours, min%60)
	}
	days := hours / 24
	return fmt.Sprintf("%dd%dh", days, hours%24)
}

func PrettyBytes(b uint64) string {
	split := func(_v uint64, _m uint64) (i uint64, d int) {
		v := float64(_v%_m) / float64(_m)
		return _v / _m, int(v * 100) //move two decimal to integer
	}
	if b < 1024 {
		return fmt.Sprintf("%dB", b)
	}
	k, d := split(b, 1024)
	if k < 1024 {
		return fmt.Sprintf("%d.%02dK", k, d)
	}
	m, d := split(k, 1024)
	if m < 1024 {
		return fmt.Sprintf("%d.%02dM", m, d)
	}
	g, d := split(m, 1024)
	return fmt.Sprintf("%d.%02dG", g, d)
}

func PrettyKBytes(k uint64) string {
	split := func(_v uint64, _m uint64) (i uint64, d int) {
		v := float64(_v%_m) / float64(_m)
		return _v / _m, int(v * 100) //move two decimal to integer
	}
	if k < 1024 {
		return fmt.Sprintf("%dK", k)
	}
	m, d := split(k, 1024)
	if m < 1024 {
		return fmt.Sprintf("%d.%02dM", m, d)
	}
	g, d := split(m, 1024)
	return fmt.Sprintf("%d.%02dG", g, d)
}

func ToBytes(v, u string) uint64 {
	value, _ := strconv.Atoi(v)
	switch u {
	case "Bytes":
		return uint64(value)
	case "KiB":
		return uint64(value) * 1024
	case "MiB":
		return uint64(value) * 1024 * 1024
	case "GiB":
		return uint64(value) * 1024 * 1024 * 1024
	case "TiB":
		return uint64(value) * 1024 * 1024 * 1024 * 1024
	default:
		return 0
	}
}

// ParseSizeBytes parses a human readable size into bytes. It accepts the
// integer+unit pairs used by ToBytes as well as catalogue-style values such as
// "10GiB", "10G", "10 GB", "10240MiB", "1.5TiB" or a bare "10" (GiB).
func ParseSizeBytes(text string) (uint64, error) {
	s := strings.ToUpper(strings.TrimSpace(text))
	if s == "" {
		return 0, fmt.Errorf("size is empty")
	}
	end := 0
	for end < len(s) && (s[end] == '.' || (s[end] >= '0' && s[end] <= '9')) {
		end++
	}
	numberText := s[:end]
	unit := strings.TrimSpace(s[end:])
	if numberText == "" {
		return 0, fmt.Errorf("invalid size %q", text)
	}
	value, err := strconv.ParseFloat(numberText, 64)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("invalid size %q", text)
	}
	var factor float64
	switch unit {
	case "", "G", "GB", "GIB":
		factor = 1 << 30
	case "B", "BYTE", "BYTES":
		factor = 1
	case "K", "KB", "KIB":
		factor = 1 << 10
	case "M", "MB", "MIB":
		factor = 1 << 20
	case "T", "TB", "TIB":
		factor = 1 << 40
	default:
		return 0, fmt.Errorf("invalid size unit in %q", text)
	}
	bytes := value * factor
	if bytes < 1 || bytes >= float64(uint64(1)<<63) {
		return 0, fmt.Errorf("size %q is out of range", text)
	}
	return uint64(bytes), nil
}

func ToKiB(v, u string) uint64 {
	value, _ := strconv.Atoi(v)
	switch u {
	case "Bytes":
		return uint64(value / 1024)
	case "KiB":
		return uint64(value)
	case "MiB":
		return uint64(value) * 1024
	case "GiB":
		return uint64(value) * 1024 * 1024
	case "TiB":
		return uint64(value) * 1024 * 1024 * 1024
	default:
		return 0
	}
}

type jsonUtils struct {
}

var JSON = jsonUtils{}

func (j jsonUtils) Marshal(v interface{}, pretty bool) ([]byte, error) {
	str, err := json.Marshal(v)
	if err != nil {
		Error("Marshal error: %s", err)
		return nil, err
	}
	if !pretty {
		return str, nil
	}
	var out bytes.Buffer
	if err := json.Indent(&out, str, "", "  "); err != nil {
		return nil, nil
	}
	return out.Bytes(), nil
}

func (j jsonUtils) MarshalSave(v interface{}, file string, pretty bool) error {
	f, err := os.OpenFile(file, os.O_RDWR|os.O_TRUNC|os.O_CREATE, 0600)
	defer f.Close()
	if err != nil {
		Error("MarshalSave: %s", err)
		return err
	}
	str, err := j.Marshal(v, pretty)
	if err != nil {
		Error("MarshalSave error: %s", err)
		return err
	}
	if _, err := f.Write(str); err != nil {
		Error("MarshalSave: %s", err)
		return err
	}
	return nil
}

func (j jsonUtils) UnmarshalLoad(v interface{}, file string) error {
	if _, err := os.Stat(file); os.IsNotExist(err) {
		return NewErr("UnmarshalLoad: file:<%s> does not exist", file)
	}
	contents, err := ioutil.ReadFile(file)
	if err != nil {
		return NewErr("UnmarshalLoad: file:<%s> %s", file, err)
	}
	if err := json.Unmarshal(contents, v); err != nil {
		return NewErr("UnmarshalLoad: %s", err)
	}
	return nil
}

type xmlUtils struct {
}

var XML = xmlUtils{}

func (x xmlUtils) Marshal(v interface{}, pretty bool) ([]byte, error) {
	if !pretty {
		str, err := xml.Marshal(v)
		if err != nil {
			Error("Marshal error: %s", err)
			return nil, err
		}
		return str, nil
	}
	str, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		Error("Marshal error: %s", err)
		return nil, err
	}
	return str, nil
}

func (x xmlUtils) MarshalSave(v interface{}, file string, pretty bool) error {
	f, err := os.OpenFile(file, os.O_RDWR|os.O_TRUNC|os.O_CREATE, 0600)
	defer f.Close()
	if err != nil {
		Error("MarshalSave: %s", err)
		return err
	}
	str, err := x.Marshal(v, true)
	if err != nil {
		Error("MarshalSave error: %s", err)
		return err
	}
	if _, err := f.Write(str); err != nil {
		Error("MarshalSave: %s", err)
		return err
	}
	return nil
}

func (x xmlUtils) UnmarshalLoad(v interface{}, file string) error {
	if _, err := os.Stat(file); os.IsNotExist(err) {
		return NewErr("UnmarshalLoad: file:<%s> does not exist", file)
	}
	contents, err := ioutil.ReadFile(file)
	if err != nil {
		return NewErr("UnmarshalLoad: file:<%s> %s", file, err)
	}
	if err := xml.Unmarshal(contents, v); err != nil {
		return NewErr("UnmarshalLoad: %s", err)
	}
	return nil
}

func (x xmlUtils) Decode(obj interface{}, data string) error {
	if err := xml.Unmarshal([]byte(data), obj); err != nil {
		Error("XML.Decode %s", err)
		return err
	}
	return nil
}

func (x xmlUtils) Encode(obj interface{}) string {
	data, err := xml.Marshal(obj)
	if err != nil {
		Error("XML.Encode %s", err)
		return ""
	}
	return string(data)
}

type Dir struct {
}

var DIR = Dir{}

func (d Dir) ListFiles(dirPth string, suffix string) (files []string, err error) {
	files = make([]string, 0, 10)

	dir, err := ioutil.ReadDir(dirPth)
	if err != nil {
		return nil, err
	}
	PthSep := string(os.PathSeparator)
	suffix = strings.ToUpper(suffix)
	for _, fi := range dir {
		if fi.IsDir() {
			continue
		}
		if strings.HasSuffix(strings.ToUpper(fi.Name()), suffix) {
			files = append(files, dirPth+PthSep+fi.Name())
		}
	}
	return files, nil
}

func (d Dir) ListDirs(dirPth string) (dirs []string, err error) {
	dirs = make([]string, 0, 10)

	dir, err := ioutil.ReadDir(dirPth)
	if err != nil {
		return nil, err
	}
	PthSep := string(os.PathSeparator)
	for _, fi := range dir {
		if !fi.IsDir() {
			continue
		}
		dirs = append(dirs, dirPth+PthSep+fi.Name())
	}
	return dirs, nil
}

func H2D8(h string) uint8 {
	v, err := strconv.ParseUint(h, 0, 8)
	if err != nil {
		Warn("H2D16: %s", err)
		return 0
	}
	return uint8(v)
}

func H2D16(h string) uint16 {
	v, err := strconv.ParseUint(h, 0, 16)
	if err != nil {
		Warn("H2D16: %s", err)
		return 0
	}
	return uint16(v)
}

func PrettyPCI(dom, bus, slot, fun uint16) string {
	return fmt.Sprintf("%04x:%02x:%02x.%x", dom, bus, slot, fun)
}

func PrettyDrive(ctl, bus, tgt, unit uint16) string {
	return fmt.Sprintf("%04x:%02x:%02x.%x", ctl, bus, tgt, unit)
}

func IsDigit(s string) bool {
	for _, v := range s {
		if unicode.IsDigit(v) {
			continue
		}
		return false
	}
	return true
}

func BasicAuth(username, password string) string {
	auth := username
	if password != "" {
		auth += ":" + password
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(auth))
}

func Wait() {
	// Buffered so a signal arriving before we block on the channel is not
	// dropped. SIGKILL cannot be caught and is intentionally not registered.
	x := make(chan os.Signal, 1)
	signal.Notify(x, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT) // Ctrl-C, TERM, Ctrl-\
	<-x
	fmt.Println("done")
}

func GetJSON(r io.ReadCloser, v interface{}) error {
	defer r.Close()
	body, err := ioutil.ReadAll(r)
	if err != nil {
		return err
	}
	Debug("GetJSON %s", body)
	if err := json.Unmarshal(body, v); err != nil {
		return err
	}
	return nil
}

func GenUUID() string {
	v := uuid.NewV4()
	return v.String()
}

func GetLocalTime(layout, value string) (time.Time, error) {
	return time.ParseInLocation(layout, value, time.Local)
}
