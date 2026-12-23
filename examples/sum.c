// Classic TD-CMA experiment: read low 4 bits X from IN(0x00), compute 1+2+...+X, output to OUT(0x40).

uint8_t input_x;
uint8_t sum;

void main(void) {
    input_x = io_in(0x00) & 0x0F;
    sum = 0;
    while (input_x != 0) {
        sum += input_x;
        input_x--;
    }
    io_out(0x40, sum);
    halt();
}
