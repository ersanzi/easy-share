package org.dromara.easyshare.drive.domain;

import com.baomidou.mybatisplus.annotation.IdType;
import com.baomidou.mybatisplus.annotation.TableId;
import com.baomidou.mybatisplus.annotation.TableName;
import lombok.Data;
import java.time.LocalDateTime;

/** 定向投递保存发送时的文件正文与双方身份，不跟随原文件后续改动。 */
@Data
@TableName("es_delivery")
public class EsDelivery {
    @TableId(value = "delivery_id", type = IdType.INPUT)
    private String deliveryId;
    private String requestId;
    private String batchId;
    private Long senderId;
    private Long recipientId;
    private String senderName;
    private String recipientName;
    private Long fileId;
    private Long sourceVersion;
    private String spaceType;
    private Long ownerId;
    private String contentPath;
    private String fileName;
    private Long fileSize;
    private String contentMd5;
    private String state;
    private LocalDateTime createdAt;
    private LocalDateTime notifiedAt;
    private LocalDateTime completedAt;
}
