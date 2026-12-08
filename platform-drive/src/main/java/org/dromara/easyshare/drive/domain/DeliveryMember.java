package org.dromara.easyshare.drive.domain;

/** 成员目录只返回显示身份，账号令牌和基础设施信息不进入客户端。 */
public record DeliveryMember(String userId, String userName, String nickName, String deptName, String avatar) {}
