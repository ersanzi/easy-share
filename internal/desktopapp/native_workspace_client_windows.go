//go:build windows

package desktopapp

import (
	"context"
	"errors"
	"fmt"
	"io"

	"easyshare/internal/drive"
)

var errNativeWorkspaceReadOnly = errors.New("此工作区仅可查看下载，本地新增与修改不会上传")

// nativeWorkspaceClient 让只读与空间绑定成为所有写路径共用的执行约束。
// 控制面仍在每次签发/提交时重算权限；本地状态不能代替服务端授权。
type nativeWorkspaceClient struct {
	*drive.Client
	space    string
	readOnly bool
	token    func() string
}

func (c *nativeWorkspaceClient) guard(ctx context.Context, token, space string, write bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.token == nil || token == "" || token != c.token() || space != c.space {
		return fmt.Errorf("工作区所属账号或空间已变化，未继续操作")
	}
	if write && c.readOnly {
		return errNativeWorkspaceReadOnly
	}
	return nil
}

func (c *nativeWorkspaceClient) Objects(ctx context.Context, token, space string) ([]drive.Object, error) {
	if err := c.guard(ctx, token, space, false); err != nil {
		return nil, err
	}
	objects, err := c.Client.ObjectsWithDirs(ctx, token, space)
	if err != nil {
		return nil, err
	}
	if err = c.guard(ctx, token, space, false); err != nil {
		return nil, err
	}
	visible := make([]drive.Object, 0, len(objects))
	for _, object := range objects {
		if object.Directory {
			visible = append(visible, object)
			continue
		}
		switch object.EffectiveRole {
		case "manage", "edit", "download":
			visible = append(visible, object)
		case "read": // 原生读取需要下载权限，纯预览文件仍在应用内使用。
		default:
			return nil, fmt.Errorf("当前服务缺少协同文件权限信息，未建立原生工作区")
		}
	}
	return visible, nil
}

func (c *nativeWorkspaceClient) Open(ctx context.Context, token, space, path string) (io.ReadCloser, int64, error) {
	if err := c.guard(ctx, token, space, false); err != nil {
		return nil, 0, err
	}
	return c.Client.Open(ctx, token, space, path)
}

func (c *nativeWorkspaceClient) OpenRange(ctx context.Context, token, space, path string, offset, length int64) (io.ReadCloser, error) {
	if err := c.guard(ctx, token, space, false); err != nil {
		return nil, err
	}
	return c.Client.OpenRange(ctx, token, space, path, offset, length)
}

func (c *nativeWorkspaceClient) UploadFileIfVersion(ctx context.Context, token, space, path, localPath string, expected *int64, report drive.ProgressFunc) error {
	if err := c.guard(ctx, token, space, true); err != nil {
		return err
	}
	return c.Client.UploadFileIfVersion(ctx, token, space, path, localPath, expected, report)
}

func (c *nativeWorkspaceClient) CreateDirectory(ctx context.Context, token, space, path string) (*drive.Object, error) {
	if err := c.guard(ctx, token, space, true); err != nil {
		return nil, err
	}
	return c.Client.CreateDirectory(ctx, token, space, path)
}

func (c *nativeWorkspaceClient) Move(ctx context.Context, token, space, from, to string) error {
	if err := c.guard(ctx, token, space, true); err != nil {
		return err
	}
	return fmt.Errorf("原生改名缺少稳定文件身份，未按路径移动")
}

func (c *nativeWorkspaceClient) MoveTracked(ctx context.Context, token, space, from, to string, fileID, version int64) error {
	if err := c.guard(ctx, token, space, true); err != nil {
		return err
	}
	return c.Client.MoveSelected(ctx, token, space, from, to, fileID, version)
}

func (c *nativeWorkspaceClient) Delete(ctx context.Context, token, space, path string) error {
	if err := c.guard(ctx, token, space, true); err != nil {
		return err
	}
	return fmt.Errorf("原生删除缺少确认记录，请在已连接的工作区或应用内删除")
}

func (c *nativeWorkspaceClient) DeleteTree(ctx context.Context, token, space, path string) error {
	if err := c.guard(ctx, token, space, true); err != nil {
		return err
	}
	return fmt.Errorf("原生目录删除缺少确认记录，请在已连接的工作区或应用内删除")
}

func (c *nativeWorkspaceClient) DeleteOperation(ctx context.Context, token, space string, fileID int64, path string, expected *int64, operationID string, recursive bool) (*drive.RecycleOperationResult, error) {
	if err := c.guard(ctx, token, space, true); err != nil {
		return nil, err
	}
	return c.Client.DeleteOperation(ctx, token, space, fileID, path, expected, operationID, recursive)
}

func (c *nativeWorkspaceClient) QueryRecycleOperation(ctx context.Context, token, space string, fileID int64, operationID string) (*drive.RecycleOperationResult, error) {
	if err := c.guard(ctx, token, space, false); err != nil {
		return nil, err
	}
	return c.Client.QueryRecycleOperation(ctx, token, space, fileID, operationID)
}

func (c *nativeWorkspaceClient) RestoreOperation(ctx context.Context, token, space string, fileID int64) (*drive.RecycleOperationResult, error) {
	if err := c.guard(ctx, token, space, true); err != nil {
		return nil, err
	}
	return c.Client.RestoreOperation(ctx, token, space, fileID)
}
