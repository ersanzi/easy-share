package org.dromara.easyshare.drive.service;

import com.baomidou.mybatisplus.core.toolkit.Wrappers;
import lombok.RequiredArgsConstructor;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.DriveKeys;
import org.dromara.easyshare.drive.DriveStorage;
import org.dromara.easyshare.drive.domain.*;
import org.dromara.easyshare.drive.mapper.*;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.nio.charset.StandardCharsets;
import java.time.LocalDateTime;
import java.time.ZoneOffset;
import java.util.*;

/** 定向投递的唯一状态所有者；身份、正文和接收授权均由控制面裁决。 */
@Service
@RequiredArgsConstructor
public class DeliveryService {
    private final EsDeliveryMapper deliveries;
    private final EsFileMapper files;
    private final EsFileVersionMapper versions;
    private final DriveStorage storage;
    private final PermissionSubjectService subjects;
    private final PermissionWriteService writes;
    private final FeaturePermissionService features;
    private final SpaceService spaces;
    private final FileRoleService roles;
    private final FileVersionService fileVersions;

    public List<DeliveryMember> members(String keyword) {
        Long actor = actor();
        String query = keyword == null ? "" : keyword.trim();
        if (query.length() > 80) throw new ServiceException("搜索内容过长");
        return deliveries.members(actor, query, 100).stream()
            .filter(member -> features.enabled(id(member.userId()), FeaturePermissionService.DRIVE))
            .toList();
    }

    /** 幂等标识与正文版本一起校验，网络重试不能改投另一个成员或新版文件。 */
    @Transactional(rollbackFor = Exception.class)
    public DeliveryView send(Long recipient, Long fileId, long version, String requestId, String batchId) {
        Long actor = LoginHelper.getUserId();
        if (recipient == null || recipient <= 0 || recipient.equals(actor) || fileId == null || fileId <= 0 || version < 0)
            throw new ServiceException("请选择有效成员和文件");
        requireKey(requestId); requireKey(batchId);
        writes.begin(recipient);
        actor();
        DeliveryMember member = requireMember(actor, recipient);
        if ("blocked".equals(deliveries.mode(recipient, actor))) throw new ServiceException("对方已暂停接收你的文件");
        EsDelivery previous = deliveries.byRequest(actor, requestId);
        if (previous != null) {
            if (!recipient.equals(previous.getRecipientId()) || !fileId.equals(previous.getFileId())
                || version != previous.getSourceVersion() || !batchId.equals(previous.getBatchId()))
                throw new ServiceException("这次发送标识已用于另一个文件，请重新选择文件发送");
            return view(previous, actor);
        }
        EsFile source = files.selectOne(Wrappers.<EsFile>lambdaQuery().eq(EsFile::getFileId, fileId)
            .eq(EsFile::getState, EsFile.STATE_ACTIVE).last("FOR UPDATE"));
        if (source == null || source.directoryEntry() || FileVersionService.version(source) != version)
            throw new ServiceException("文件已变化，请刷新后重新发送");
        String prefix = requireSource(source, actor);
        if (EsFile.TYPE_SHARED.equals(source.getSpaceType())) requireSource(source, recipient);
        String content = source.getContentPath();
        long size = FileVersionService.size(source);
        String md5 = source.getContentMd5();
        if (content == null) {
            fileVersions.snapshot(actor, source.getSpaceType(), source.getOwnerId(), prefix, source.getFilePath());
            EsFileVersion snapshot = versions.selectOne(Wrappers.<EsFileVersion>lambdaQuery()
                .eq(EsFileVersion::getFileId, fileId).eq(EsFileVersion::getVersionId, version));
            if (snapshot == null) throw new ServiceException("文件版本留档未完成，请重试");
            content = snapshot.getStoragePath(); md5 = snapshot.getContentMd5();
        }
        if (content == null || !(content.startsWith(".content/") || content.startsWith(".versions/")))
            throw new ServiceException("文件正文尚未发布，请重新上传");
        DriveStorage.ObjectMetadata metadata = storage.metadataAt(prefix, content);
        if (metadata == null || metadata.size() != size) throw new ServiceException("文件正文缺失或大小不一致");
        if (md5 == null || !md5.matches("[a-fA-F0-9]{32}")) md5 = storage.md5At(prefix, content);
        if (md5 == null || !md5.matches("[a-fA-F0-9]{32}")) throw new ServiceException("文件校验信息不可用");
        SysUserDept sender = subjects.requireActiveUser(actor);
        EsDelivery row = new EsDelivery();
        row.setDeliveryId(UUID.randomUUID().toString()); row.setRequestId(requestId); row.setBatchId(batchId);
        row.setSenderId(actor); row.setRecipientId(recipient);
        row.setSenderName(name(sender.getNickName(), sender.getUserName()));
        row.setRecipientName(name(member.nickName(), member.userName()));
        row.setFileId(fileId); row.setSourceVersion(version); row.setSpaceType(source.getSpaceType());
        row.setOwnerId(source.getOwnerId()); row.setContentPath(content);
        row.setFileName(source.getFileName()); row.setFileSize(size); row.setContentMd5(md5.toLowerCase(Locale.ROOT));
        row.setState("pending"); row.setCreatedAt(LocalDateTime.now(ZoneOffset.UTC));
        if (deliveries.insert(row) != 1) throw new ServiceException("发送记录保存失败，请重试");
        return view(row, actor);
    }

    public DeliveryPage history(String direction, String cursor, int limit, String keyword) {
        Long actor = actor();
        if (!Set.of("all", "sent", "received").contains(direction)) throw new ServiceException("历史筛选无效");
        if (limit < 1 || limit > 100) throw new ServiceException("每页记录数量无效");
        keyword = keyword == null ? "" : keyword.trim();
        if (keyword.length() > 80) throw new ServiceException("搜索内容过长");
        LocalDateTime afterTime = null; String afterId = null;
        if (cursor != null && !cursor.isBlank()) {
            if (cursor.length() > 160) throw new ServiceException("历史翻页标识无效");
            try {
                String[] value = new String(Base64.getUrlDecoder().decode(cursor), StandardCharsets.UTF_8).split("\\|", 2);
                afterTime = LocalDateTime.parse(value[0]); afterId = UUID.fromString(value[1]).toString();
            } catch (RuntimeException error) { throw new ServiceException("历史翻页标识无效"); }
        }
        List<EsDelivery> rows = deliveries.history(actor, direction, afterTime, afterId, limit + 1, keyword);
        boolean more = rows.size() > limit;
        List<EsDelivery> page = more ? rows.subList(0, limit) : rows;
        String next = "";
        if (more) {
            EsDelivery last = page.get(page.size() - 1);
            next = Base64.getUrlEncoder().withoutPadding().encodeToString(
                (last.getCreatedAt() + "|" + last.getDeliveryId()).getBytes(StandardCharsets.UTF_8));
        }
        return new DeliveryPage(page.stream().map(row -> view(row, actor)).toList(), next);
    }

    public List<DeliveryView> pending() {
        Long actor = actor();
        return deliveries.pending(actor).stream().map(row -> view(row, actor)).toList();
    }

    public List<DeliveryView> states(List<String> ids) {
        Long actor = actor();
        if (ids == null || ids.size() > 100) throw new ServiceException("收发状态查询数量无效");
        if (ids.isEmpty()) return List.of();
        for (String id : ids) try { UUID.fromString(id); } catch (RuntimeException invalid) { throw new ServiceException("收发状态标识无效"); }
        return deliveries.states(actor, ids).stream().map(row -> view(row, actor)).toList();
    }

    public List<DeliveryPreference> preferences() { return deliveries.preferences(actor()); }

    @Transactional(rollbackFor = Exception.class)
    public void preference(Long sender, String mode) {
		preference(sender, mode, false);
	}

	/** 全局默认只补首次偏好，不能覆盖用户在另一台客户端明确设置的接收方式。 */
	@Transactional(rollbackFor = Exception.class)
	public String preference(Long sender, String mode, boolean onlyIfUnset) {
        Long actor = LoginHelper.getUserId();
        if (sender == null || sender <= 0 || sender.equals(actor) || !Set.of("manual", "auto", "blocked").contains(mode))
            throw new ServiceException("接收方式无效");
        writes.begin(sender); actor();
        if (deliveries.knownSender(actor, sender) == 0) throw new ServiceException("尚未收到这位成员的文件");
        if (onlyIfUnset) {
            deliveries.setInitialMode(actor, sender, mode);
            String saved = deliveries.mode(actor, sender);
            if (saved == null) throw new ServiceException("接收方式未保存");
            return saved;
        }
        if (deliveries.setMode(actor, sender, mode) != 1) throw new ServiceException("接收方式未保存");
        return mode;
    }

    @Transactional(rollbackFor = Exception.class)
    public void seen(String deliveryId) {
        Long actor = actor();
        EsDelivery row = owned(actor, deliveryId, false);
        if (!actor.equals(row.getRecipientId())) throw new ServiceException("只有接收人可以确认提醒");
        if (deliveries.markSeen(actor, deliveryId) != 1) throw new ServiceException("提醒状态未保存");
    }

    public record DownloadTicket(String url, String fileName, long fileSize, String contentMd5, String lanUrl) {
        public DownloadTicket(String url, String fileName, long fileSize, String contentMd5) {
            this(url, fileName, fileSize, contentMd5, null);
        }
    }

    @Transactional(rollbackFor = Exception.class)
    public DownloadTicket download(String deliveryId) {
		return download(deliveryId, false);
	}

	@Transactional(rollbackFor = Exception.class)
	public DownloadTicket download(String deliveryId, boolean automatic) {
        Long actor = LoginHelper.getUserId();
        writes.begin(); actor();
        EsDelivery row = owned(actor, deliveryId, true);
        if (!downloadAllowed(row, actor)) throw new ServiceException("该文件已撤回、接收已暂停或你没有下载权限");
        if (automatic && !"auto".equals(deliveries.mode(actor, row.getSenderId())))
            throw new ServiceException("接收方式已变化，请检查文件后下载");
        String prefix = prefix(row);
        var metadata = storage.metadataAt(prefix, row.getContentPath());
        if (metadata == null || metadata.size() != row.getFileSize()) throw new ServiceException("文件正文暂不可用，请联系发送人");
        var urls = storage.presignDeliveryGetUrlsAt(prefix, row.getContentPath());
        return new DownloadTicket(urls.url(), row.getFileName(), row.getFileSize(), row.getContentMd5(), urls.lanUrl());
    }

    @Transactional(rollbackFor = Exception.class)
    public DeliveryView transition(String deliveryId, String action) {
        Long actor = LoginHelper.getUserId();
        writes.begin(); actor();
        EsDelivery row = owned(actor, deliveryId, true);
        String next;
        if ("revoke".equals(action) && actor.equals(row.getSenderId())) next = "revoked";
        else if ("reject".equals(action) && actor.equals(row.getRecipientId())) next = "rejected";
        else if ("complete".equals(action) && actor.equals(row.getRecipientId())) next = "downloaded";
        else throw new ServiceException("无权执行这项收发操作");
        if (next.equals(row.getState())) return view(row, actor);
        if (!"pending".equals(row.getState()) && !("downloaded".equals(row.getState()) && "revoked".equals(next)))
            throw new ServiceException("文件状态已经变化，请刷新历史记录");
        if ("downloaded".equals(next) && !downloadAllowed(row, actor)) throw new ServiceException("文件下载权限已变化");
        if (deliveries.transition(deliveryId, row.getState(), next) != 1) throw new ServiceException("文件状态已经变化，请刷新");
        row.setState(next); row.setCompletedAt(LocalDateTime.now(ZoneOffset.UTC));
        return view(row, actor);
    }

    private Long actor() {
        Long actor = LoginHelper.getUserId(); subjects.requireActiveUser(actor);
        if (!features.enabled(actor, FeaturePermissionService.DRIVE)) throw new ServiceException("你的账号未开通网盘和成员收发");
        return actor;
    }

    private DeliveryMember requireMember(Long actor, Long recipient) {
        DeliveryMember member = deliveries.member(actor, recipient);
        if (member == null || !features.enabled(recipient, FeaturePermissionService.DRIVE))
            throw new ServiceException("成员不存在、已停用或尚未开通文件收发");
        subjects.requireActiveUser(recipient);
        return member;
    }

    private String requireSource(EsFile row, Long actor) {
        if (EsFile.TYPE_PERSONAL.equals(row.getSpaceType()) && actor.equals(row.getOwnerId())) return DriveKeys.userPrefix(actor);
        if (EsFile.TYPE_SHARED.equals(row.getSpaceType()) && row.getOwnerId() != null && row.getOwnerId() >= 0) {
            if (row.getOwnerId() > 0) spaces.checkReadableFileScope(actor, row.getSpaceType(), row.getOwnerId());
            else spaces.checkSharedReadable(actor);
            roles.assertDownloadable(row, actor); return org.dromara.easyshare.drive.DriveScope.prefix(row.getSpaceType(), row.getOwnerId());
        }
        throw new ServiceException("没有这份文件的发送或下载权限");
    }

    private boolean downloadAllowed(EsDelivery row, Long actor) {
        if (!actor.equals(row.getRecipientId()) || !Set.of("pending", "downloaded").contains(row.getState())
            || "blocked".equals(deliveries.mode(actor, row.getSenderId()))) return false;
        // 所有调用入口已经验证 actor；下载与完成回执还持有实时权限保护锁。
        // 个人投递按明确接收人授权；共享文件还须保留实时的文件下载资格。
        if (EsFile.TYPE_SHARED.equals(row.getSpaceType())) {
            EsFile source = files.selectById(row.getFileId());
            if (source == null || !EsFile.STATE_ACTIVE.equals(source.getState())) return false;
            try { requireSource(source, actor); } catch (ServiceException denied) { return false; }
        }
        return true;
    }

    private EsDelivery owned(Long actor, String deliveryId, boolean lock) {
        try { UUID.fromString(deliveryId); } catch (RuntimeException invalid) { throw new ServiceException("文件记录不存在"); }
        EsDelivery row = lock ? deliveries.lockOwned(actor, deliveryId) : deliveries.owned(actor, deliveryId);
        if (row == null) throw new ServiceException("文件记录不存在或无权访问");
        return row;
    }

    private DeliveryView view(EsDelivery row, Long actor) {
        String mode = actor.equals(row.getRecipientId()) ? deliveries.mode(actor, row.getSenderId()) : "";
        return new DeliveryView(row.getDeliveryId(), row.getBatchId(), row.getSenderId().toString(), row.getRecipientId().toString(),
            row.getSenderName(), row.getRecipientName(), row.getFileName(), row.getFileSize(), row.getContentMd5(),
            row.getState(), instant(row.getCreatedAt()), instant(row.getNotifiedAt()), instant(row.getCompletedAt()),
            mode == null ? "" : mode, downloadAllowed(row, actor));
    }

    private static String prefix(EsDelivery row) {
        return org.dromara.easyshare.drive.DriveScope.prefix(row.getSpaceType(), row.getOwnerId());
    }
    private static String instant(LocalDateTime value) { return value == null ? "" : value.toInstant(ZoneOffset.UTC).toString(); }
    private static String name(String nick, String user) { return nick == null || nick.isBlank() ? user : nick; }
    private static Long id(String value) { return Long.valueOf(value); }
    private static void requireKey(String value) {
        if (value == null || !value.matches("[a-zA-Z0-9-]{16,64}")) throw new ServiceException("发送标识无效");
    }
}
