// Command neuvoicesd 是 neuvoices 的 HTTP/WebSocket 服务入口。
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/zeromicro/go-zero/core/logx"

	"github.com/corecraft-io/neuvoices/internal/config"
	"github.com/corecraft-io/neuvoices/internal/server"
)

func main() {
	cfgPath := config.DefaultPath()
	flag.StringVar(&cfgPath, "f", cfgPath, "配置文件路径（也可用环境变量 NEUVOICES_CONFIG）")
	flag.Parse()

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		os.Exit(1)
	}
	srv, err := server.New(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动失败: %v\n", err)
		os.Exit(1)
	}
	logx.Infof("neuvoices %s 监听 http://%s:%d（前端: %s）", server.Version, cfg.Host, cfg.Port, cfg.Auth.FrontendURL)
	if len(srv.EnabledProviders()) > 0 {
		logx.Infof("已启用 OAuth 登录: %v", srv.EnabledProviders())
	} else {
		logx.Infof("未配置 OAuth 登录提供方（Google/GitHub）；本地开发可开启 Auth.DevLogin")
	}
	srv.Start()
}
