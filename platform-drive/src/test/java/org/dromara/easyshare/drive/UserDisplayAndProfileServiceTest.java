package org.dromara.easyshare.drive;

import com.baomidou.mybatisplus.core.MybatisConfiguration;
import com.baomidou.mybatisplus.core.metadata.TableInfoHelper;
import org.apache.ibatis.builder.MapperBuilderAssistant;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.easyshare.drive.domain.EsUserProfile;
import org.dromara.easyshare.drive.domain.SysDeptRow;
import org.dromara.easyshare.drive.domain.SysUserDept;
import org.dromara.easyshare.drive.mapper.EsUserProfileMapper;
import org.dromara.easyshare.drive.mapper.SysDeptRowMapper;
import org.dromara.easyshare.drive.mapper.SysUserDeptMapper;
import org.dromara.easyshare.drive.service.DriveIds;
import org.dromara.easyshare.drive.service.UserDisplayService;
import org.dromara.easyshare.drive.service.UserProfileService;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.anyCollection;
import static org.mockito.Mockito.*;

class UserDisplayAndProfileServiceTest {

    @BeforeAll
    static void initMetadata() {
        TableInfoHelper.initTableInfo(new MapperBuilderAssistant(new MybatisConfiguration(), ""), EsUserProfile.class);
    }

    @Test
    void userDisplayServiceBatchesLookupsAndFallsBackToUserName() {
        SysUserDeptMapper userMapper = mock(SysUserDeptMapper.class);
        SysDeptRowMapper deptMapper = mock(SysDeptRowMapper.class);
        UserDisplayService service = new UserDisplayService(userMapper, deptMapper);

        SysUserDept u1 = new SysUserDept();
        u1.setUserId(1L); u1.setUserName("alice"); u1.setNickName("爱丽丝");
        SysUserDept u2 = new SysUserDept();
        u2.setUserId(2L); u2.setUserName("bob"); u2.setNickName("  ");
        when(userMapper.selectByIds(anyCollection())).thenReturn(List.of(u1, u2));

        SysDeptRow d10 = new SysDeptRow();
        d10.setDeptId(10L); d10.setDeptName("研发部");
        when(deptMapper.selectByIds(anyCollection())).thenReturn(List.of(d10));

        Map<Long, String> users = service.userNamesById(List.of(1L, 2L, 0L));
        assertEquals(Map.of(1L, "爱丽丝", 2L, "bob"), users);
        verify(userMapper, times(1)).selectByIds(anyCollection());
        verify(userMapper, never()).selectById(any());

        Map<Long, String> depts = service.deptNamesById(List.of(10L));
        assertEquals(Map.of(10L, "研发部"), depts);
        verify(deptMapper, times(1)).selectByIds(anyCollection());
        verify(deptMapper, never()).selectById(any());
    }

    @Test
    void driveIdsParsesPositiveSnowflakeAndDeptCsv() {
        assertEquals(1234567890123456789L, DriveIds.parsePositiveId("1234567890123456789", "bad"));
        assertThrows(ServiceException.class, () -> DriveIds.parsePositiveId("0", "bad"));
        assertThrows(ServiceException.class, () -> DriveIds.parsePositiveId("-1", "bad"));
        assertThrows(ServiceException.class, () -> DriveIds.parseNumericId("", "empty", "bad"));
        assertTrue(DriveIds.deptListContains("10,20,30", 20L));
        assertFalse(DriveIds.deptListContains("10,200,30", 20L));
        assertFalse(DriveIds.deptListContains("", 20L));
    }

    @Test
    void userProfileServiceRejectsInvalidPayloadAndPersistsValidPng() {
        EsUserProfileMapper mapper = mock(EsUserProfileMapper.class);
        UserProfileService service = new UserProfileService(mapper);

        assertThrows(ServiceException.class, () -> service.saveAvatar(1L, new byte[0]));
        assertThrows(ServiceException.class, () -> service.saveAvatar(1L, "not-an-image-at-all".getBytes()));

        byte[] png = new byte[]{(byte) 0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0};
        EsUserProfile savedMeta = new EsUserProfile();
        savedMeta.setUserId(1L);
        savedMeta.setAvatarMime("image/png");
        when(mapper.selectById(1L)).thenReturn(null);
        when(mapper.selectOne(any())).thenReturn(savedMeta);

        String url = service.saveAvatar(1L, png);
        assertEquals("/easyshare/profile/avatars/1?v=0", url);
        verify(mapper).insert(any(EsUserProfile.class));
    }
}
