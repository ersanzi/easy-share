package org.dromara.easyshare.drive;

import org.dromara.easyshare.drive.domain.EsFile;
import org.dromara.easyshare.drive.mapper.EsFileMapper;
import org.junit.jupiter.api.Test;
import org.springframework.test.util.ReflectionTestUtils;
import java.util.List;
import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.Mockito.*;
import static org.mockito.ArgumentMatchers.any;

class DrivePublishedListingTest {
    @Test void hiddenKeysAndMovedDirectoryAliasesNeverReappearWhileSameNameNewFileWins() {
        DriveStorage storage = new DriveStorage(new DriveProperties());
        EsFileMapper mapper = mock(EsFileMapper.class);
        ReflectionTestUtils.setField(storage, "fileMapper", mapper);
        EsFile shadow = row("old-folder", EsFile.STATE_PURGED, null);
        shadow.setDirectory(true);
        EsFile current = row("report.pdf", EsFile.STATE_ACTIVE, ".content/new");
        current.setFileSize(42L);
        when(mapper.selectList(any())).thenReturn(List.of(shadow, row("report.pdf", EsFile.STATE_RECYCLED, null), current));
        List<DriveObject> result = ReflectionTestUtils.invokeMethod(storage, "withPublished", "users/1/", List.of(
            new DriveObject("old-folder/", 0, null), new DriveObject(".uploads/temp", 20, null),
            new DriveObject(".content/new", 42, null), new DriveObject(".versions/old", 11, null),
            new DriveObject("report.pdf", 10, null), new DriveObject("legacy.txt", 7, null)));
        assertNotNull(result);
        assertEquals(List.of("report.pdf", "legacy.txt"), result.stream().map(DriveObject::path).toList());
        assertEquals(42, result.get(0).size());
    }

    private static EsFile row(String path, String state, String content) {
        EsFile row = new EsFile(); row.setFilePath(path); row.setState(state); row.setContentPath(content);
        row.setDirectory(false); return row;
    }
}
