package org.dromara.easyshare.drive.domain;

/** 成员管理的只读显示投影；不包含口令、联系方式或登录 IP。 */
public record AdminUserDirectoryRow(String userId, String userName, String nickName, String deptName,
                                    String status, String createTime, String loginDate, String deptId) {
    public AdminUserDirectoryRow(String userId, String userName, String nickName, String deptName, String status, String createTime, String loginDate) {
        this(userId, userName, nickName, deptName, status, createTime, loginDate, "");
    }
}
