package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
	"io/ioutil"
	"net/http"
	"path"
	"strings"
	"text/template"
	"time"
)

func GetArg(r *http.Request, name string) (string, bool) {
	vars := mux.Vars(r)
	value, ok := vars[name]
	return value, ok
}

func GetData(r *http.Request, v interface{}) error {
	defer r.Body.Close()
	body, err := ioutil.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(body), v); err != nil {
		return err
	}
	return nil
}

func GetQueryOne(req *http.Request, name string) string {
	query := req.URL.Query()
	if values, ok := query[name]; ok {
		return values[0]
	}
	return ""
}

func ResponseJson(w http.ResponseWriter, v interface{}) {
	str, err := json.Marshal(v)
	if err == nil {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(str)
	} else {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func ResponseXML(w http.ResponseWriter, v string) {
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(v))
}

func ResponseMsg(w http.ResponseWriter, code int, message string) {
	if code == 0 && message == "" {
		message = "success"
	}
	ret := struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}{
		Code:    code,
		Message: message,
	}
	ResponseJson(w, ret)
}

var pubDir = ""

func SetStatic(dir string) {
	pubDir = dir
}

func GetStatic() string {
	return pubDir
}

func GetFile(name string) string {
	return fmt.Sprintf("%s/%s", pubDir, name)
}

func ParseFiles(w http.ResponseWriter, name string, data interface{}) error {
	file := path.Base(name)
	tmpl, err := template.New(file).Funcs(template.FuncMap{
		"prettyBytes":  libstar.PrettyBytes,
		"prettyKBytes": libstar.PrettyKBytes,
		"prettySecs":   libstar.PrettySecs,
		"prettyPCI":    libstar.PrettyPCI,
		"prettyDrive":  libstar.PrettyDrive,
	}).ParseFiles(name)
	if err != nil {
		_, _ = fmt.Fprintf(w, "template.ParseFiles %s", err)
		return err
	}
	if err := tmpl.Execute(w, data); err != nil {
		_, _ = fmt.Fprintf(w, "template.ParseFiles %s", err)
		return err
	}
	return nil
}

func GetAuth(req *http.Request) (name, pass string, ok bool) {
	if t, err := req.Cookie("token"); err == nil {
		if sess := service.SERVICE.Session.Get(t.Value); sess != nil {
			now := time.Now()
			expired, _ := libstar.GetLocalTime(time.RFC3339, sess.Expires)
			if now.Before(expired) {
				name, pass, ok = ParseBasicAuth(sess.Value)
			}
		}
	} else {
		name, pass, ok = req.BasicAuth()
	}
	return name, pass, ok
}

func GetUser(req *http.Request) (schema.User, bool) {
	name, _, _ := GetAuth(req)
	libstar.Debug("GetUser %s", name)
	user, ok := service.SERVICE.Users.Get(name)
	if ok {
		if obj, err := req.Cookie("token"); err == nil {
			user.Session = obj.Value
		}
	}
	return user, ok
}

func Base64Decode(value string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(value)
}

func ParseBasicAuth(auth string) (username, password string, ok bool) {
	c, err := Base64Decode(auth)
	if err != nil {
		return
	}
	cs := string(c)
	s := strings.IndexByte(cs, ':')
	if s < 0 {
		return
	}
	return cs[:s], cs[s+1:], true
}

func Base64Encode(value string) string {
	return base64.StdEncoding.EncodeToString([]byte(value))
}

func UpdateCookie(w http.ResponseWriter, req *http.Request, user schema.User) {
	if user.Session == "" {
		libstar.Info("UpdateCookie session is empty for %s", req.URL)
		return
	}
	expired := time.Now().Add(time.Minute * 480)
	sess := &schema.Session{
		Uuid:    user.Session,
		Client:  req.RemoteAddr,
		Value:   Base64Encode(user.Name + ":" + user.Password),
		Expires: expired.Format(time.RFC3339),
	}
	service.SERVICE.Session.Mod(sess)
	http.SetCookie(w, &http.Cookie{
		Name:    "token",
		Value:   sess.Uuid,
		Path:    "/",
		Expires: expired,
	})
	http.SetCookie(w, &http.Cookie{
		Name:    "user",
		Value:   user.Name,
		Path:    "/",
		Expires: expired,
	})
}
