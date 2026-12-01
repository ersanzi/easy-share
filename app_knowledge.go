// 桌面端知识问答与文档阅读/下载网关桥接。
package main

import (
	"easyshare/internal/knowledge"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// KnowledgeProcessDriveFile 显式提交当前网盘版本入库，不向前端暴露原件地址。
func (a *App) KnowledgeProcessDriveFile(fileID, versionID string) (knowledge.ProcessingJob, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.ProcessingJob{}, err
	}
	return client.KnowledgeProcessDriveFile(a.ctx, fileID, versionID)
}

// KnowledgeStatus 获取知识登录态（是否配置/登录、服务器地址、用户名）。
func (a *App) KnowledgeStatus() (knowledge.StatusView, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.StatusView{}, err
	}
	result, err := client.KnowledgeStatus(a.ctx)
	a.reportError("knowledge status", err)
	return result, err
}

// KnowledgeLogin 登录知识服务；服务器地址形如 http://192.168.1.10:8000。
func (a *App) KnowledgeLogin(serverURL, username, password string) (knowledge.StatusView, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.StatusView{}, err
	}
	result, err := client.KnowledgeLogin(a.ctx, strings.TrimSpace(serverURL), username, password)
	a.reportError("knowledge login", err)
	return result, err
}

// KnowledgeLogout 退出知识服务登录。
func (a *App) KnowledgeLogout() error {
	client, err := a.coreClient()
	if err == nil {
		err = client.KnowledgeLogout(a.ctx)
	}
	a.reportError("knowledge logout", err)
	return err
}

// KnowledgeHealth 探测知识服务健康度（文档规模/LLM 状态）。
func (a *App) KnowledgeHealth() (knowledge.Health, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.Health{}, err
	}
	result, err := client.KnowledgeHealth(a.ctx)
	a.reportError("knowledge health", err)
	return result, err
}

// KnowledgeAsk 向知识服务提问；多跳检索链路可能较慢，属预期行为。
func (a *App) KnowledgeAsk(question string) (knowledge.Answer, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.Answer{}, err
	}
	result, err := client.KnowledgeAsk(a.ctx, question)
	a.reportError("knowledge ask", err)
	return result, err
}

// KnowledgeDocuments 拉知识库文档清单（最近更新排序）。
func (a *App) KnowledgeDocuments(limit int) (knowledge.DocumentList, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.DocumentList{}, err
	}
	result, err := client.KnowledgeDocuments(a.ctx, limit)
	a.reportError("knowledge documents", err)
	return result, err
}

// KnowledgeDocument 读取知识文档阅读页数据（结构化正文 + 元数据）。
func (a *App) KnowledgeDocument(fileID, versionID string) (knowledge.DocumentView, error) {
	client, err := a.coreClient()
	if err != nil {
		return knowledge.DocumentView{}, err
	}
	result, err := client.KnowledgeDocument(a.ctx, fileID, versionID)
	a.reportError("knowledge document", err)
	return result, err
}

// KnowledgeDownload 下载知识文档原件到用户选择的位置；返回保存路径（取消时为空）。
func (a *App) KnowledgeDownload(fileID, versionID, filename string) (string, error) {
	client, err := a.coreClient()
	if err != nil {
		return "", err
	}

	// 先让用户选保存位置，取消时不发起下载；避免保存框停留期间占着远端流
	defaultName := filepath.Base(strings.TrimSpace(filename))
	if defaultName == "." || defaultName == "" {
		defaultName = "文档"
	}
	target, dialogErr := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "保存文档原件",
		DefaultFilename: defaultName,
	})
	if dialogErr != nil {
		a.reportError("knowledge download dialog", dialogErr)
		return "", dialogErr
	}
	if target == "" {
		return "", nil
	}

	response, err := client.KnowledgeDocumentSource(a.ctx, fileID, versionID)
	if err != nil {
		a.reportError("knowledge download", err)
		return "", err
	}
	defer response.Body.Close()

	file, err := os.Create(target)
	if err != nil {
		a.reportError("knowledge download create", err)
		return "", err
	}
	if _, err := io.Copy(file, response.Body); err != nil {
		_ = file.Close()
		_ = os.Remove(target)
		a.reportError("knowledge download write", err)
		return "", err
	}
	if err := file.Close(); err != nil {
		a.reportError("knowledge download close", err)
		return "", err
	}
	return target, nil
}
