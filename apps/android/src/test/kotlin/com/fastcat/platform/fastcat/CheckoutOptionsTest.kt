package com.fastcat.platform.fastcat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class CheckoutOptionsTest {
    @Test fun noBadgeWithoutADiscount() {
        assertNull(discountLabel(0))
        assertNull(discountLabel(-1))
    }

    @Test fun badgeKeepsBasisPointPrecisionAndDropsOnlyTrailingZeros() {
        assertEquals("−0.01%", discountLabel(1))
        assertEquals("−8.5%", discountLabel(850))
        assertEquals("−12.34%", discountLabel(1234))
        assertEquals("−40%", discountLabel(4000))
        assertEquals("−100%", discountLabel(10000))
    }
}
