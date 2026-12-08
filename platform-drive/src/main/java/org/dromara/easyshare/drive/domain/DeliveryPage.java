package org.dromara.easyshare.drive.domain;
import java.util.List;

public record DeliveryPage(List<DeliveryView> items, String nextCursor) {}
