package org.dromara.easyshare.drive;

import cn.dev33.satoken.annotation.SaCheckLogin;
import org.dromara.common.core.domain.R;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

/** 云盘协议能力显式协商；旧服务端的空清单不能冒充目录支持。 */
@SaCheckLogin
@RestController
@RequestMapping("/easyshare/drive")
public class DriveCapabilityController {
    @GetMapping("/capabilities")
    public R<Capabilities> capabilities() {
        return R.ok(new Capabilities(true, 1, true, true, true, true, true));
    }

    public record Capabilities(boolean persistentDirectories, int protocolVersion,
                               boolean recycleSnapshots, boolean recycleBatches,
                               boolean recycleOperations, boolean uploadCommitVerification, boolean pagedDirectoryListing) {
        /** 旧构造器不声明分页能力，保持已有调用及协议用例兼容。 */
        public Capabilities(boolean persistentDirectories, int protocolVersion, boolean recycleSnapshots,
                            boolean recycleBatches, boolean recycleOperations, boolean uploadCommitVerification) {
            this(persistentDirectories, protocolVersion, recycleSnapshots, recycleBatches, recycleOperations, uploadCommitVerification, false);
        }
    }
}
