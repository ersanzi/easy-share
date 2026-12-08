package org.dromara.easyshare.drive.domain;

/** 每个接收人分别决定如何接收某个发送人的文件。 */
public record DeliveryPreference(String senderId, String senderName, String mode) {}
