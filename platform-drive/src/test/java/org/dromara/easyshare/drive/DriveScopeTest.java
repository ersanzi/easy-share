package org.dromara.easyshare.drive;

import org.dromara.common.core.exception.ServiceException;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.*;

class DriveScopeTest {
    @Test void keepsLegacyNamespacesAndSeparatesEqualPathsInTeams() {
        assertEquals("users/22/", DriveScope.prefix("personal", 22L));
        assertEquals("shared/", DriveScope.prefix("shared", 0L));
        assertEquals("shared", DriveScope.fileType("1876001234567891001"));
        assertEquals(1876001234567891001L, DriveScope.owner("1876001234567891001", 22L));
        assertNotEquals(DriveScope.prefix("shared", 1001L) + "资料.docx",
            DriveScope.prefix("shared", 1002L) + "资料.docx");
    }

    @Test void rejectsUnknownAndOverflowWithoutFallingBackToPersonal() {
        for (String input : new String[]{"team", "department", "0", "-1", "01", "../shared", "9223372036854775808"})
            assertThrows(ServiceException.class, () -> DriveScope.owner(input, 22L), input);
    }
}
