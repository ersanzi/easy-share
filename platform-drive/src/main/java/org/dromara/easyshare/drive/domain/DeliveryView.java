package org.dromara.easyshare.drive.domain;

/** 投递视图隐藏对象键；下载地址仅在授权下载接口中签发。 */
public record DeliveryView(String deliveryId, String batchId, String senderId, String recipientId,
    String senderName, String recipientName, String fileName, long fileSize, String contentMd5,
    String state, String createdAt, String notifiedAt, String completedAt, String receiveMode,
    boolean canDownload) {}
