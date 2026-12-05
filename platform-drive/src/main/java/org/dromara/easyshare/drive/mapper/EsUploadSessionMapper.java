package org.dromara.easyshare.drive.mapper;

import org.dromara.common.mybatis.core.mapper.BaseMapperPlus;
import org.dromara.easyshare.drive.domain.EsUploadSession;

/**
 * Multipart 上传会话 Mapper。
 *
 * @author EasyShare
 */
public interface EsUploadSessionMapper extends BaseMapperPlus<EsUploadSession, EsUploadSession> {
    /** 提交与放弃只锁自己的会话，跨实例重试也只会发布一次。 */
    @org.apache.ibatis.annotations.Select("SELECT * FROM es_upload_session WHERE session_id = #{id} FOR UPDATE")
    EsUploadSession lockById(@org.apache.ibatis.annotations.Param("id") long id);
}
